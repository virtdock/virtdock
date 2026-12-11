/** The time window charts show, shared by the dashboard and node pages and
 * remembered in the browser. */
export const RANGES = [
	{ minutes: 5, label: '5m' },
	{ minutes: 15, label: '15m' },
	{ minutes: 60, label: '1h' }
] as const;

const KEY = 'virtdock.range';

class TimeRange {
	minutes = $state(15);

	constructor() {
		if (typeof localStorage === 'undefined') return;
		const saved = Number(localStorage.getItem(KEY));
		if (RANGES.some((r) => r.minutes === saved)) this.minutes = saved;
	}

	set(minutes: number) {
		this.minutes = minutes;
		try {
			localStorage.setItem(KEY, String(minutes));
		} catch {
			/* private mode */
		}
	}
}

export const timeRange = new TimeRange();
