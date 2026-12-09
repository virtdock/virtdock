/** OS presets for the create wizard. Ids are libosinfo short-id URLs. */
export interface OSPreset {
	id: string;
	label: string;
	group: string;
	osinfo?: string;
	family: 'linux' | 'windows' | 'bsd' | 'other';
	vcpus: number;
	memGiB: number;
	diskGiB: number;
	efi?: boolean;
	secureBoot?: boolean;
	tpm?: boolean;
	note?: string;
	/** Name stored with the VM and shown on its page; defaults to label. Empty for none. */
	name?: string;
}

// Presets name distributions, not releases, so the list does not go stale:
// resources and firmware suit current releases, and the installer ISO
// decides the version. libosinfo ids are versionless where libosinfo has
// one (fedora/unknown, archlinux/rolling, ...), otherwise the generic
// "Linux 2024" id rather than a release the user may not install.
const genericLinux = 'http://libosinfo.org/linux/2024';


export const presets: OSPreset[] = [
	{ id: 'debian', label: 'Debian', group: 'Linux', osinfo: genericLinux, family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20 },
	{ id: 'ubuntu', label: 'Ubuntu', group: 'Linux', osinfo: genericLinux, family: 'linux', vcpus: 2, memGiB: 4, diskGiB: 25 },
	{ id: 'fedora', label: 'Fedora', group: 'Linux', osinfo: 'http://fedoraproject.org/fedora/unknown', family: 'linux', vcpus: 2, memGiB: 4, diskGiB: 25, efi: true },
	{ id: 'rhel', label: 'Red Hat Enterprise Linux', name: 'RHEL', group: 'Linux', osinfo: 'http://redhat.com/rhel/unknown', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'alma', label: 'AlmaLinux', group: 'Linux', osinfo: genericLinux, family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'rocky', label: 'Rocky Linux', group: 'Linux', osinfo: 'http://rockylinux.org/rocky/unknown', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'opensuse', label: 'openSUSE', group: 'Linux', osinfo: 'http://opensuse.org/opensuse/unknown', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 25, efi: true },
	{ id: 'arch', label: 'Arch Linux', group: 'Linux', osinfo: 'http://archlinux.org/archlinux/rolling', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'alpine', label: 'Alpine Linux', group: 'Linux', osinfo: genericLinux, family: 'linux', vcpus: 1, memGiB: 0.5, diskGiB: 8 },
	{ id: 'nixos', label: 'NixOS', group: 'Linux', osinfo: 'http://nixos.org/nixos/unknown', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'talos', label: 'Talos Linux (Kubernetes)', name: 'Talos Linux', group: 'Linux', osinfo: genericLinux, family: 'linux', vcpus: 2, memGiB: 4, diskGiB: 20, efi: true },
	{ id: 'linux', label: 'Other Linux', name: 'Linux', group: 'Linux', osinfo: genericLinux, family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20 },
	{ id: 'win11', label: 'Windows', group: 'Windows', osinfo: 'http://microsoft.com/win/11', family: 'windows', vcpus: 4, memGiB: 8, diskGiB: 80, efi: true, secureBoot: true, tpm: true, note: 'Windows 11 requires UEFI, Secure Boot and a TPM 2.0 (Windows 10 runs fine with them too). Attach the virtio-win ISO as a second CD to install virtio drivers.' },
	{ id: 'winserver', label: 'Windows Server', group: 'Windows', osinfo: 'http://microsoft.com/win/2k25', family: 'windows', vcpus: 4, memGiB: 8, diskGiB: 64, efi: true, secureBoot: true, tpm: true },
	{ id: 'freebsd', label: 'FreeBSD', group: 'BSD', family: 'bsd', vcpus: 2, memGiB: 2, diskGiB: 20 },
	{ id: 'openbsd', label: 'OpenBSD', group: 'BSD', family: 'bsd', vcpus: 1, memGiB: 1, diskGiB: 16 },
	{ id: 'other', label: 'Other / unknown', name: '', group: 'Other', family: 'other', vcpus: 1, memGiB: 1, diskGiB: 16 }
];
