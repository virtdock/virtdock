import type { NodeSetupToken } from './api.ts';

/** The command that sets a new machine up as a node: it downloads the
 * setup script from virtdock and runs it as root with the one-time code.
 * A self-signed virtdock is trusted by its pinned key only. */
export function setupCommand(t: NodeSetupToken, origin: string): string {
	const base = (t.baseURL || origin).replace(/\/+$/, '');
	const curl = t.pin ? `curl -fsSLk --pinnedpubkey '${t.pin}'` : 'curl -fsSL';
	return `${curl} ${base}/api/node-setup/script | sudo sh -s -- --token ${t.token}`;
}

/** Whether an address only works on this computer, so a new machine
 * can't reach virtdock through it. */
export function localOnly(url: string): boolean {
	try {
		const h = new URL(url).hostname;
		return h === 'localhost' || h.endsWith('.localhost') || h.startsWith('127.') || h === '[::1]';
	} catch {
		return false;
	}
}
