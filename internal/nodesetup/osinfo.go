// Package nodesetup turns a fresh Linux machine into a libvirt host that
// virtdock can manage, following docs/node-setup.md: it is the logic of the
// virtdock-node command.
package nodesetup

import (
	"bufio"
	"context"
	"fmt"
	"slices"
	"strings"
)

// Family groups distributions that are set up the same way.
type Family string

const (
	Debian Family = "debian" // Debian, Ubuntu and their relatives: apt, one libvirtd
	Fedora Family = "fedora" // Fedora: dnf, one libvirt daemon per driver
	RHEL   Family = "rhel"   // RHEL, Rocky, Alma, CentOS Stream: dnf, modular daemons
	Arch   Family = "arch"   // Arch, CachyOS, Manjaro, EndeavourOS: pacman, one libvirtd
)

// OS is the machine's distribution, from /etc/os-release.
type OS struct {
	ID, Name, Version string
	Family            Family
	Arch              string // amd64, arm64
}

// ParseOSRelease reads /etc/os-release. It fails for distributions it
// doesn't know how to set up.
func ParseOSRelease(content, arch string) (OS, error) {
	v := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		k, val, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if ok {
			v[k] = strings.Trim(val, `"'`)
		}
	}
	o := OS{ID: v["ID"], Name: v["PRETTY_NAME"], Version: v["VERSION_ID"], Arch: arch}
	if o.Name == "" {
		o.Name = strings.TrimSpace(v["NAME"] + " " + o.Version)
	}
	like := append([]string{o.ID}, strings.Fields(v["ID_LIKE"])...)
	switch {
	case slices.Contains(like, "debian") || slices.Contains(like, "ubuntu"):
		o.Family = Debian
	case slices.Contains(like, "arch"):
		o.Family = Arch
	case o.ID == "fedora":
		o.Family = Fedora
	case slices.ContainsFunc(like, func(s string) bool { return s == "rhel" || s == "centos" || s == "fedora" }):
		o.Family = RHEL
	default:
		return o, fmt.Errorf("%s isn't supported yet: virtdock-node knows Debian, Ubuntu, Fedora, RHEL, Rocky, Alma and Arch Linux (and their derivatives). Follow docs/node-setup.md by hand instead", nonEmpty(o.Name, o.ID, "this distribution"))
	}
	if arch != "amd64" && arch != "arm64" {
		return o, fmt.Errorf("CPU architecture %s isn't supported (amd64 and arm64 are)", arch)
	}
	return o, nil
}

func nonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// Packages are what to install: Required must all install; Optional are
// tried one by one, as some releases don't have them all (virtiofsd is
// part of QEMU on older Ubuntu).
func (o OS) Packages() (required, optional []string) {
	switch o.Family {
	case Debian:
		qemu, fw := "qemu-system-x86", "ovmf"
		if o.Arch == "arm64" {
			qemu, fw = "qemu-system-arm", "qemu-efi-aarch64"
		}
		return []string{qemu, "qemu-utils", "libvirt-daemon-system", "libvirt-clients", "dnsmasq-base", "netcat-openbsd", "nfs-common"},
			[]string{fw, "swtpm", "swtpm-tools", "virtiofsd"}
	case Arch:
		// iptables-nft: libvirt's NAT network needs it (Arch lists it as
		// optional). openbsd-netcat is optional: it conflicts with
		// gnu-netcat, and virtdock uses virt-ssh-helper when nc is missing.
		qemu, fw := "qemu-system-x86", "edk2-ovmf"
		if o.Arch == "arm64" {
			qemu, fw = "qemu-system-aarch64", "edk2-aarch64"
		}
		return []string{qemu, "qemu-img", "libvirt", "dnsmasq", "iptables-nft", "nfs-utils"},
			[]string{fw, "swtpm", "virtiofsd", "openbsd-netcat", "dmidecode"}
	case Fedora:
		fw := "edk2-ovmf"
		if o.Arch == "arm64" {
			fw = "edk2-aarch64"
		}
		return []string{"@virtualization", "nmap-ncat", "nfs-utils"}, []string{fw, "swtpm", "swtpm-tools", "virtiofsd"}
	default:
		fw := "edk2-ovmf"
		if o.Arch == "arm64" {
			fw = "edk2-aarch64"
		}
		return []string{"qemu-kvm", "libvirt", "libvirt-client", "nmap-ncat", "nfs-utils"}, []string{fw, "swtpm", "swtpm-tools", "virtiofsd"}
	}
}

// installCmd installs packages without questions.
func (o OS) installCmd(pkgs ...string) []string {
	switch o.Family {
	case Debian:
		return append([]string{"env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "--no-install-recommends"}, pkgs...)
	case Arch:
		return append([]string{"pacman", "-S", "--needed", "--noconfirm"}, pkgs...)
	}
	return append([]string{"dnf", "install", "-y"}, pkgs...)
}

// install installs packages. On Arch a stale package database makes
// downloads fail; then it upgrades the whole system with them, as Arch
// doesn't support partial upgrades (pacman -Sy alone).
func (o OS) install(ctx context.Context, r Runner, pkgs ...string) (string, error) {
	out, err := r.Run(ctx, o.installCmd(pkgs...)...)
	if err != nil && o.Family == Arch {
		return r.Run(ctx, append([]string{"pacman", "-Syu", "--needed", "--noconfirm"}, pkgs...)...)
	}
	return out, err
}

// installedCmd succeeds when the package is installed. dnf groups are
// checked through their main package.
func (o OS) installedCmd(pkg string) []string {
	switch o.Family {
	case Debian:
		return []string{"dpkg-query", "-W", "-f=${Status}", pkg}
	case Arch:
		return []string{"pacman", "-Qq", pkg} // also finds what provides it
	}
	if pkg == "@virtualization" {
		pkg = "libvirt-daemon-kvm"
	}
	return []string{"rpm", "-q", "--whatprovides", pkg}
}

// Modular reports whether libvirt runs one daemon per driver.
func (o OS) Modular() bool { return o.Family == Fedora || o.Family == RHEL }

// sshd is the SSH server's unit and package.
func (o OS) sshd() (unit, pkg string) {
	switch o.Family {
	case Debian:
		return "ssh", "openssh-server"
	case Arch:
		return "sshd", "openssh"
	}
	return "sshd", "openssh-server"
}

// modularDrivers are the per-driver daemons; each has a socket that
// starts it on demand.
var modularDrivers = []string{"qemu", "network", "nodedev", "nwfilter", "secret", "storage", "interface", "proxy"}
