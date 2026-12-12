package nodesetup

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const docsURL = "https://github.com/virtdock/virtdock/blob/main/docs/"

// Facts are what the report's to-do list is made from.
type Facts struct {
	Hostname  string
	OS        OS
	User      string // virtdock's user on this node
	Address   string // this node's address as virtdock sees it
	SSHPort   int
	CPUVirt   bool  // VT-x / AMD-V in the CPU flags (always true on arm64)
	KVM       bool  // /dev/kvm exists
	IOMMU     bool  // IOMMU groups exist: PCI passthrough is possible
	Firewalld bool  // firewalld runs
	LANBridge bool  // a bridge other than libvirt's, Docker's or Podman's
	FreeBytes int64 // free space for VM disks; -1 unknown
	Sudoers   bool  // the sudoers rule was asked for
}

// Gather reads the facts.
func Gather(ctx context.Context, r Runner, o OS) Facts {
	f := Facts{OS: o, FreeBytes: -1, CPUVirt: o.Arch == "arm64"}
	if b, err := r.ReadFile("/proc/cpuinfo"); err == nil {
		for l := range strings.SplitSeq(string(b), "\n") {
			if strings.HasPrefix(l, "flags") && (strings.Contains(l, " vmx") || strings.Contains(l, " svm")) {
				f.CPUVirt = true
				break
			}
		}
	}
	f.KVM = r.Exists("/dev/kvm")
	if out, err := r.Query(ctx, "ls", "/sys/kernel/iommu_groups"); err == nil && strings.TrimSpace(out) != "" {
		f.IOMMU = true
	}
	out, _ := r.Query(ctx, "systemctl", "is-active", "firewalld")
	f.Firewalld = strings.TrimSpace(out) == "active"
	if out, err := r.Query(ctx, "ip", "-o", "link", "show", "type", "bridge"); err == nil {
		f.LANBridge = hasLANBridge(out)
	}
	if out, err := r.Query(ctx, "df", "-B1", "--output=avail", imagesDir); err == nil {
		lines := strings.Fields(out)
		if n, err := strconv.ParseInt(lines[len(lines)-1], 10, 64); err == nil {
			f.FreeBytes = n
		}
	}
	return f
}

// hasLANBridge reads `ip -o link show type bridge` and ignores the bridges
// libvirt, Docker and Podman make for their own networks.
func hasLANBridge(ipOut string) bool {
	for l := range strings.SplitSeq(ipOut, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimSuffix(f[1], ":"), "@")
		switch {
		case strings.HasPrefix(name, "virbr"), strings.HasPrefix(name, "docker"),
			strings.HasPrefix(name, "br-"), strings.HasPrefix(name, "podman"),
			strings.HasPrefix(name, "cni"), strings.HasPrefix(name, "lxdbr"):
		default:
			return true
		}
	}
	return false
}

// Enrollment outcome for the report.
type EnrollResult struct {
	Tried bool
	Node  Enrolled
	Err   error
}

// Report is the markdown file left on the node: what was done and what's
// left to do.
func Report(f Facts, res []Result, en EnrollResult, dryRun bool, now time.Time) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	title := "virtdock node setup"
	if dryRun {
		title += " (dry run: nothing was changed)"
	}
	w("# %s: %s\n\n", title, f.Hostname)
	w("%s, %s. Run again at any time: steps that are done already are skipped.\n\n", f.OS.Name, now.Format("2006-01-02 15:04"))

	w("## What was done\n\n| Step | Result |\n| ---- | ------ |\n")
	for _, r := range res {
		st := string(r.Status)
		switch r.Status {
		case Already:
			st = "done before"
		case Done:
			st = "done"
		case Failed:
			st = "**failed**"
		case NeedsYou:
			st = "**needs you**"
		}
		w("| %s | %s |\n", r.Step.Title, st)
	}
	if en.Tried {
		switch {
		case en.Err != nil:
			w("| Add this node to virtdock | **failed** |\n")
		case dryRun:
			w("| Add this node to virtdock | would do |\n")
		default:
			w("| Add this node to virtdock | done: %s |\n", en.Node.Name)
		}
	}
	w("\n")

	var todo []string
	add := func(format string, a ...any) { todo = append(todo, fmt.Sprintf(format, a...)) }
	for _, r := range res {
		if r.Err == nil || r.Status == Already {
			continue
		}
		switch r.Status {
		case Failed:
			add("**%s failed.** Fix what the error says and run virtdock-node again:\n\n  ```\n  %s\n  ```", r.Step.Title, indent(errText(r.Err)))
		case Partly, NeedsYou:
			add("%s", errText(r.Err))
		}
	}
	if !f.CPUVirt && !f.KVM {
		add("**Turn on hardware virtualization** (Intel VT-x or AMD-V/SVM) in the BIOS or UEFI setup, then reboot. Without it there is no `/dev/kvm` and VMs crawl. See [step 1](%snode-setup.md#1-check-the-hardware).", docsURL)
	}
	switch {
	case en.Err != nil:
		add("**Add the node in virtdock by hand**: %s\n\n  In virtdock, **Nodes → Add node**, address `%s`. The SSH key is in place already.", en.Err, nodeURI(f))
	case !en.Tried && !dryRun:
		add("**Add the node in virtdock**: **Nodes → Add node**, address `%s`. If virtdock doesn't know this node's host key yet, it asks you to trust it (or see [step 6](%snode-setup.md#test-the-key-and-trust-the-nodes-host-key)).", nodeURI(f), docsURL)
	}
	if !f.LANBridge {
		add("**Optional: a bridge to the LAN**, so VMs get addresses on your network instead of behind NAT (`default`, 192.168.122.0/24). It changes how this machine itself connects, so do it at the console or with the rollback the guide sets up: [step 8](%snode-setup.md#8-optional-a-bridge-to-the-lan).", docsURL)
	}
	if !f.Firewalld {
		var fw string
		switch f.OS.Family {
		case Debian:
			fw = "Debian and Ubuntu don't have it: `sudo apt install -y firewalld && sudo systemctl enable --now firewalld && sudo firewall-cmd --permanent --add-service=ssh && sudo firewall-cmd --reload` (turn off `ufw` first if you use it)."
		case Arch:
			fw = "`sudo pacman -S --needed firewalld && sudo systemctl enable --now firewalld && sudo firewall-cmd --permanent --add-service=ssh && sudo firewall-cmd --reload` (turn off `ufw` first if you use it)."
		default:
			fw = "`sudo systemctl enable --now firewalld`."
		}
		add("**Optional: firewalld**, for virtdock's Firewall tab. %s", fw)
	}
	if !f.Sudoers {
		add("**Optional: sudo for the firewall and power buttons.** Run virtdock-node again without `--no-sudoers`, or see [step 7](%snode-setup.md#7-optional-sudo-for-firewall-and-power).", docsURL)
	}
	if f.CPUVirt && !f.IOMMU {
		add("**Optional: PCI passthrough** (a GPU or a disk controller for one VM) needs VT-d / AMD-Vi turned on in the BIOS, and `intel_iommu=on` on the kernel command line on Intel.")
	}
	if f.FreeBytes >= 0 && f.FreeBytes < 50<<30 {
		add("**Little space for VM disks**: %.0f GB free in %s. Put the images on a larger disk, or add a storage pool on one in virtdock (Storage).", float64(f.FreeBytes)/(1<<30), imagesDir)
	}
	add("**Moving VMs between nodes** needs a few more things (root SSH keys between the nodes, open ports, matching networks): see [Migrating VMs](%smigration.md). Shared storage on NFS needs `no_root_squash` in the NAS's export, or QEMU can't create disks there.", docsURL)

	w("## Left to do\n\n")
	for i, t := range todo {
		w("%d. %s\n", i+1, t)
	}
	w("\n## Details\n\n")
	w("- virtdock logs in as `%s` with its own SSH key; the user has no password and is in the groups `libvirt` and the system-log group.\n", f.User)
	w("- The full output of every command is in `/var/log/virtdock-node.log`.\n")
	w("- The steps follow [Setting up a new node](%snode-setup.md), which explains each one.\n", docsURL)
	return b.String()
}

func nodeURI(f Facts) string {
	addr := f.Address
	if addr == "" {
		addr = f.Hostname
	}
	if strings.Contains(addr, ":") {
		addr = "[" + addr + "]"
	}
	uri := "ssh://" + f.User + "@" + addr
	if f.SSHPort != 0 && f.SSHPort != 22 {
		uri += ":" + strconv.Itoa(f.SSHPort)
	}
	return uri
}

func indent(s string) string { return strings.ReplaceAll(strings.TrimSpace(s), "\n", "\n  ") }
