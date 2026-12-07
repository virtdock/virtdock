export type ToastKind = 'info' | 'success' | 'error';

export interface Toast {
	id: number;
	kind: ToastKind;
	message: string;
}

class Toasts {
	items = $state<Toast[]>([]);
	private seq = 0;

	push(kind: ToastKind, message: string, timeout = 5000) {
		const id = ++this.seq;
		this.items.push({ id, kind, message });
		setTimeout(() => this.dismiss(id), timeout);
	}

	dismiss(id: number) {
		this.items = this.items.filter((t) => t.id !== id);
	}
}

export const toasts = new Toasts();

/** Run an async action, reporting failure (and optionally success) as a toast. */
export async function attempt<T>(fn: () => Promise<T>, success?: string): Promise<T | undefined> {
	try {
		const r = await fn();
		if (success) toasts.push('success', success);
		return r;
	} catch (e) {
		toasts.push('error', e instanceof Error ? e.message : String(e), 9000);
		return undefined;
	}
}

/** Like attempt(), but reports whether the action succeeded. */
export async function succeeded(fn: () => Promise<unknown>, success?: string): Promise<boolean> {
	try {
		await fn();
		if (success) toasts.push('success', success);
		return true;
	} catch (e) {
		toasts.push('error', e instanceof Error ? e.message : String(e), 9000);
		return false;
	}
}
