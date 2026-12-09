import type { NodeSummary, VMDetail } from '../api';
import { attempt, toasts } from '../stores/toast.svelte';

/** Shared props of every VM detail tab. */
export interface VMProps {
	node: NodeSummary;
	vm: VMDetail;
	reload: () => Promise<void>;
}

/** Run a configuration change; report pending-restart and reload. */
export async function change(
	fn: () => Promise<{ pendingRestart?: boolean } | void | undefined>,
	ok: string,
	reload: () => Promise<void>
): Promise<boolean> {
	let failed = true;
	const r = await attempt(async () => {
		const out = await fn();
		failed = false;
		return out;
	});
	if (failed) return false;
	if (r && 'pendingRestart' in r && r.pendingRestart) {
		toasts.push('info', `${ok}. The change takes effect after the VM is shut down and started again.`, 8000);
	} else {
		toasts.push('success', ok);
	}
	await reload();
	return true;
}

export const isRunning = (s: string) => s === 'running' || s === 'paused' || s === 'blocked' || s === 'pmsuspended';

export const GiB = 1024 ** 3;
export const MiB = 1024 ** 2;

export const osName = (id?: string) => {
	if (!id) return '';
	const m = id.match(/^https?:\/\/([^/]+)\/(.+)$/);
	if (!m) return id;
	// Versionless ids end in "unknown" (fedora/unknown) or "rolling".
	const parts = m[2].split('/').filter((p) => p !== 'unknown' && p !== 'rolling');
	const name = parts[0].replace(/^win$/, 'Windows');
	return `${name.charAt(0).toUpperCase()}${name.slice(1)} ${parts.slice(1).join(' ')}`.trim();
};
