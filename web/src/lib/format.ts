export function bytes(n: number | undefined, digits = 1): string {
	if (n === undefined || n === null || !isFinite(n)) return '–';
	const u = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB'];
	let i = 0;
	while (Math.abs(n) >= 1024 && i < u.length - 1) {
		n /= 1024;
		i++;
	}
	return `${n.toFixed(i === 0 ? 0 : digits)} ${u[i]}`;
}

export function rate(n: number | undefined): string {
	if (n === undefined || !isFinite(n)) return '–';
	return bytes(n) + '/s';
}

export function pct(n: number | undefined, digits = 1): string {
	if (n === undefined || n === null || !isFinite(n)) return '–';
	return `${n.toFixed(digits)}%`;
}

export function duration(seconds: number | undefined): string {
	if (!seconds) return '–';
	const d = Math.floor(seconds / 86400);
	const h = Math.floor((seconds % 86400) / 3600);
	const m = Math.floor((seconds % 3600) / 60);
	if (d > 0) return `${d}d ${h}h`;
	if (h > 0) return `${h}h ${m}m`;
	return `${m}m`;
}

const timeFmt = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' });
const timeSecFmt = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const dateTimeFmt = new Intl.DateTimeFormat(undefined, {
	month: 'short',
	day: 'numeric',
	hour: '2-digit',
	minute: '2-digit',
	second: '2-digit'
});

export function clock(t: number | string, seconds = false): string {
	const d = new Date(t);
	return (seconds ? timeSecFmt : timeFmt).format(d);
}

const dayFmt = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short' });
const dayTimeFmt = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

/** A time axis label fitting a span (ms): seconds for minutes, the day
 * for days. */
export function axisTime(t: number, span: number): string {
	if (span > 36 * 3600000) return dayFmt.format(new Date(t));
	return clock(t, span < 10 * 60000);
}

/** A sample's time in a tooltip: with the day once the span is longer than
 * one. */
export function pointTime(t: number, span: number): string {
	return span > 20 * 3600000 ? dayTimeFmt.format(new Date(t)) : clock(t, true);
}

export function dateTime(t: number | string): string {
	return dateTimeFmt.format(new Date(t));
}

/** "5 min ago" style relative time. */
export function ago(t: number | string): string {
	const s = Math.round((Date.now() - new Date(t).getTime()) / 1000);
	if (s < 10) return 'just now';
	if (s < 60) return `${s}s ago`;
	if (s < 3600) return `${Math.floor(s / 60)} min ago`;
	if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
	return dateTime(t);
}
