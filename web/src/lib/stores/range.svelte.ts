/** The time window charts show, shared by the dashboard and node pages and
 * remembered in the browser. Ranges up to LIVE_MAX come from the samples
 * the server keeps in memory and update live; longer ones are averages
 * from the database's metric history (refreshed every minute). */
export const RANGES: readonly { minutes: number; label: string; long?: boolean }[] = [
	{ minutes: 5, label: '5m' },
	{ minutes: 15, label: '15m' },
	{ minutes: 60, label: '1h' },
	{ minutes: 6 * 60, label: '6h', long: true },
	{ minutes: 24 * 60, label: '24h', long: true },
	{ minutes: 7 * 24 * 60, label: '7d', long: true },
	{ minutes: 30 * 24 * 60, label: '30d', long: true }
];

/** The longest range the live samples cover. */
export const LIVE_MAX = 60;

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
