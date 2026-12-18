/** Metrics over a long range, averaged by the server from its metric
 * history. Loaded on start and every minute while anyone has it started. */
export class RangeHistory<R> {
	data: R = $state() as R;
	/** End of the window last loaded (unix ms). */
	to = $state(Date.now());
	loading = $state(true);
	error = $state('');
	private users = 0;
	private timer?: ReturnType<typeof setInterval>;
	/** Called when the last user stops it. */
	onIdle?: () => void;

	constructor(
		private fetch: (from: number, to: number) => Promise<R>,
		private minutes: number,
		empty: R
	) {
		this.data = empty;
	}

	async load() {
		const to = Date.now();
		try {
			this.data = await this.fetch(to - this.minutes * 60000, to);
			this.to = to;
			this.error = '';
		} catch (e) {
			this.error = e instanceof Error ? e.message : String(e);
		} finally {
			this.loading = false;
		}
	}

	/** Starts loading; the returned function stops it (for $effect). */
	start(intervalMs = 60000) {
		if (this.users++ === 0) {
			this.load();
			this.timer = setInterval(() => !document.hidden && this.load(), intervalMs);
		}
		return () => {
			if (--this.users === 0) {
				clearInterval(this.timer);
				this.onIdle?.();
			}
		};
	}
}

// Deliberately not reactive: sharedRange is called from $derived, which
// may not change reactive state, and nothing renders from this map.
// eslint-disable-next-line svelte/prefer-svelte-reactivity
const shared = new Map<string, RangeHistory<unknown>>();

/** One RangeHistory per key while in use, so charts showing the same data
 * (the dashboard's CPU and memory charts) share their requests. */
export function sharedRange<R>(key: string, make: () => RangeHistory<R>): RangeHistory<R> {
	let h = shared.get(key) as RangeHistory<R> | undefined;
	if (!h) {
		h = make();
		h.onIdle = () => shared.delete(key);
		shared.set(key, h as RangeHistory<unknown>);
	}
	return h;
}
