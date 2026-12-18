import { afterEach, describe, expect, it, vi } from 'vitest';
import { ago, axisTime, bytes, clock, duration, pct, pointTime, rate } from './format';

describe('bytes', () => {
	it('uses binary units', () => {
		expect(bytes(0)).toBe('0 B');
		expect(bytes(1023)).toBe('1023 B');
		expect(bytes(1024)).toBe('1.0 KiB');
		expect(bytes(1.5 * 1024 ** 3)).toBe('1.5 GiB');
		expect(bytes(20 * 1024 ** 3, 0)).toBe('20 GiB');
	});
	it('shows a dash for missing values', () => {
		expect(bytes(undefined)).toBe('–');
		expect(bytes(NaN)).toBe('–');
		expect(bytes(Infinity)).toBe('–');
	});
	it('stops at the largest unit', () => {
		expect(bytes(1024 ** 6)).toBe('1024.0 PiB');
	});
});

describe('rate, pct, duration', () => {
	it('formats rates and percentages', () => {
		expect(rate(2048)).toBe('2.0 KiB/s');
		expect(rate(undefined)).toBe('–');
		expect(pct(42.123)).toBe('42.1%');
		expect(pct(42.6, 0)).toBe('43%');
		expect(pct(undefined)).toBe('–');
	});
	it('formats uptime', () => {
		expect(duration(0)).toBe('–');
		expect(duration(59)).toBe('0m');
		expect(duration(3 * 3600 + 5 * 60)).toBe('3h 5m');
		expect(duration(2 * 86400 + 4 * 3600)).toBe('2d 4h');
	});
});

describe('ago', () => {
	afterEach(() => vi.useRealTimers());
	it('describes recent times', () => {
		vi.useFakeTimers();
		vi.setSystemTime(new Date('2026-01-01T12:00:00Z'));
		const before = (s: number) => Date.now() - s * 1000;
		expect(ago(before(3))).toBe('just now');
		expect(ago(before(30))).toBe('30s ago');
		expect(ago(before(5 * 60))).toBe('5 min ago');
		expect(ago(before(3 * 3600))).toBe('3 h ago');
	});
});

describe('axisTime, pointTime', () => {
	const t = Date.UTC(2026, 11, 18, 14, 30, 15);
	const h = 3600000;
	it('shows the time of day for spans up to a day and a half', () => {
		expect(axisTime(t, 5 * 60000)).toBe(clock(t, true));
		expect(axisTime(t, 24 * h)).toBe(clock(t));
	});
	it('shows the day for longer spans', () => {
		const label = axisTime(t, 7 * 24 * h);
		expect(label).not.toBe(clock(t));
		expect(label).toMatch(/18/);
	});
	it('adds the day to tooltips once the span is longer than one', () => {
		expect(pointTime(t, h)).toBe(clock(t, true));
		expect(pointTime(t, 30 * 24 * h)).toMatch(/18/);
	});
});
