import { vmApi, type VMPoint } from '../api';

/** Polls a VM's metric history (kept by the backend, ~1 point per poll). */
export class VMMetricsPoller {
	points = $state<VMPoint[]>([]);
	private timer?: ReturnType<typeof setInterval>;

	constructor(
		private node: string,
		private vm: string,
		private max = 720
	) {}

	async tick() {
		const since = this.points.at(-1)?.t ?? 0;
		try {
			const fresh = await vmApi.metrics(this.node, this.vm, since);
			if (fresh.length) {
				const all = since ? [...this.points, ...fresh] : fresh;
				this.points = all.length > this.max ? all.slice(-this.max) : all;
			}
		} catch {
			/* transient */
		}
	}

	start(intervalMs = 2000) {
		this.tick();
		this.timer = setInterval(() => !document.hidden && this.tick(), intervalMs);
		return () => clearInterval(this.timer);
	}
}
