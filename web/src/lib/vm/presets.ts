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
}

export const presets: OSPreset[] = [
	{ id: 'debian13', label: 'Debian 13 (trixie)', group: 'Linux', osinfo: 'http://debian.org/debian/13', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20 },
	{ id: 'debian12', label: 'Debian 12 (bookworm)', group: 'Linux', osinfo: 'http://debian.org/debian/12', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20 },
	{ id: 'ubuntu2404', label: 'Ubuntu 24.04 LTS', group: 'Linux', osinfo: 'http://ubuntu.com/ubuntu/24.04', family: 'linux', vcpus: 2, memGiB: 4, diskGiB: 25 },
	{ id: 'ubuntu2204', label: 'Ubuntu 22.04 LTS', group: 'Linux', osinfo: 'http://ubuntu.com/ubuntu/22.04', family: 'linux', vcpus: 2, memGiB: 4, diskGiB: 25 },
	{ id: 'fedora', label: 'Fedora 43', group: 'Linux', osinfo: 'http://fedoraproject.org/fedora/43', family: 'linux', vcpus: 2, memGiB: 4, diskGiB: 25, efi: true },
	{ id: 'alma10', label: 'AlmaLinux 10', group: 'Linux', osinfo: 'http://almalinux.org/almalinux/10', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'rocky9', label: 'Rocky Linux 9', group: 'Linux', osinfo: 'http://rockylinux.org/rocky/9', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'arch', label: 'Arch Linux', group: 'Linux', osinfo: 'http://archlinux.org/archlinux/rolling', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20, efi: true },
	{ id: 'opensuse', label: 'openSUSE Tumbleweed', group: 'Linux', osinfo: 'http://opensuse.org/opensuse/tumbleweed', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 25, efi: true },
	{ id: 'alpine', label: 'Alpine Linux', group: 'Linux', osinfo: 'http://alpinelinux.org/alpinelinux/3.21', family: 'linux', vcpus: 1, memGiB: 0.5, diskGiB: 8 },
	{ id: 'talos', label: 'Talos Linux (Kubernetes)', group: 'Linux', osinfo: 'http://libosinfo.org/linux/2024', family: 'linux', vcpus: 2, memGiB: 4, diskGiB: 20, efi: true },
	{ id: 'linux', label: 'Other Linux (2024+)', group: 'Linux', osinfo: 'http://libosinfo.org/linux/2024', family: 'linux', vcpus: 2, memGiB: 2, diskGiB: 20 },
	{ id: 'win11', label: 'Windows 11', group: 'Windows', osinfo: 'http://microsoft.com/win/11', family: 'windows', vcpus: 4, memGiB: 8, diskGiB: 80, efi: true, secureBoot: true, tpm: true, note: 'Windows 11 requires UEFI, Secure Boot and a TPM 2.0. Attach the virtio-win ISO as a second CD to install virtio drivers.' },
	{ id: 'win10', label: 'Windows 10', group: 'Windows', osinfo: 'http://microsoft.com/win/10', family: 'windows', vcpus: 2, memGiB: 4, diskGiB: 64, efi: true },
	{ id: 'win2k25', label: 'Windows Server 2025', group: 'Windows', osinfo: 'http://microsoft.com/win/2k25', family: 'windows', vcpus: 4, memGiB: 8, diskGiB: 64, efi: true, secureBoot: true, tpm: true },
	{ id: 'win2k22', label: 'Windows Server 2022', group: 'Windows', osinfo: 'http://microsoft.com/win/2k22', family: 'windows', vcpus: 4, memGiB: 4, diskGiB: 64, efi: true },
	{ id: 'freebsd', label: 'FreeBSD 14', group: 'BSD', osinfo: 'http://freebsd.org/freebsd/14.2', family: 'bsd', vcpus: 2, memGiB: 2, diskGiB: 20 },
	{ id: 'openbsd', label: 'OpenBSD 7', group: 'BSD', osinfo: 'http://openbsd.org/openbsd/7.6', family: 'bsd', vcpus: 1, memGiB: 1, diskGiB: 16 },
	{ id: 'other', label: 'Other / unknown', group: 'Other', family: 'other', vcpus: 1, memGiB: 1, diskGiB: 16 }
];
