import type { CloudInitSimple } from '#lib/api.ts';

// What the create wizard's cloud-init step remembers between VMs: the
// account and public keys people use everywhere. Never the password.
const storeKey = 'virtdock.cloudInit';

export interface Remembered {
	user?: string;
	sshKeys?: string[];
	timezone?: string;
}

export function remembered(): Remembered {
	try {
		return JSON.parse(localStorage.getItem(storeKey) ?? '{}') as Remembered;
	} catch {
		return {};
	}
}

export function remember(s: CloudInitSimple) {
	try {
		const r: Remembered = { user: s.user, sshKeys: s.sshKeys?.filter((k) => k.trim()), timezone: s.timezone };
		localStorage.setItem(storeKey, JSON.stringify(r));
	} catch {
		// private mode or full: not worth bothering anyone about
	}
}

/** The login most images of a distribution use, as a default account name. */
export function defaultUser(presetId: string): string {
	return (
		{ debian: 'debian', ubuntu: 'ubuntu', fedora: 'fedora', rhel: 'cloud-user', alma: 'almalinux', rocky: 'rocky', opensuse: 'opensuse', arch: 'arch', alpine: 'alpine' } as Record<string, string>
	)[presetId] ?? 'admin';
}

/** Alpine has no bash by default. */
export function defaultShell(presetId: string): string {
	return presetId === 'alpine' ? '/bin/sh' : '/bin/bash';
}

/** Where to find a distribution's cloud images. */
export const imageSites: Record<string, { label: string; url: string }> = {
	debian: { label: 'cloud.debian.org (genericcloud, qcow2)', url: 'https://cloud.debian.org/images/cloud/' },
	ubuntu: { label: 'cloud-images.ubuntu.com (.img is qcow2)', url: 'https://cloud-images.ubuntu.com/' },
	fedora: { label: 'Fedora Cloud (qcow2)', url: 'https://fedoraproject.org/cloud/download' },
	alma: { label: 'AlmaLinux GenericCloud', url: 'https://repo.almalinux.org/almalinux/' },
	rocky: { label: 'Rocky Linux GenericCloud', url: 'https://rockylinux.org/download' },
	opensuse: { label: 'openSUSE Minimal-VM (Cloud)', url: 'https://get.opensuse.org/leap/' },
	arch: { label: 'Arch Linux cloudimg', url: 'https://geo.mirror.pkgbuild.com/images/latest/' },
	alpine: { label: 'Alpine cloud images (nocloud)', url: 'https://alpinelinux.org/cloud/' },
	talos: { label: 'Talos Image Factory (nocloud, qcow2)', url: 'https://factory.talos.dev/' }
};

export const docsURL = 'https://docs.cloud-init.io/en/latest/reference/examples.html';

/** Pieces to add to cloud-config, for people learning it. */
export const snippets: { label: string; text: string }[] = [
	{
		label: 'A user with an SSH key',
		text: `users:
  - name: admin
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
    ssh_authorized_keys:
      - ssh-ed25519 AAAA... you@laptop
`
	},
	{
		label: 'Install packages',
		text: `package_update: true
package_upgrade: true
packages:
  - qemu-guest-agent
  - curl
`
	},
	{
		label: 'Run commands',
		text: `# Run as root at the end of the first boot.
runcmd:
  - systemctl start qemu-guest-agent
  - echo "set up by cloud-init" > /etc/motd
`
	},
	{
		label: 'Write a file',
		text: `write_files:
  - path: /etc/motd
    permissions: '0644'
    content: |
      Welcome!
`
	},
	{
		label: 'Time zone and locale',
		text: `timezone: Europe/Oslo
locale: en_US.UTF-8
`
	},
	{
		label: 'Reboot when done',
		text: `power_state:
  mode: reboot
  condition: true
`
	}
];

/** A start for people who write cloud-config themselves. */
export function starter(name: string, user: string, keys: string[]): string {
	const k = keys.filter((x) => x.trim());
	return `#cloud-config
# cloud-init runs this once, on the first boot.
# Examples: ${docsURL}

hostname: ${name}

users:
  - name: ${user}
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
    ssh_authorized_keys:
${(k.length ? k : ['ssh-ed25519 AAAA... you@laptop']).map((x) => `      - ${x}`).join('\n')}

package_update: true
packages:
  - qemu-guest-agent

runcmd:
  - systemctl start qemu-guest-agent
`;
}
