import { describe, expect, it } from 'vitest';
import { GiB, isRunning, MiB, osName } from './util';

describe('osName', () => {
	it('turns libosinfo ids into names', () => {
		expect(osName('http://debian.org/debian/13')).toBe('Debian 13');
		expect(osName('http://microsoft.com/win/11')).toBe('Windows 11');
		expect(osName('http://archlinux.org/archlinux/rolling')).toBe('Archlinux');
		expect(osName('http://fedoraproject.org/fedora/unknown')).toBe('Fedora');
	});
	it('passes other values through', () => {
		expect(osName(undefined)).toBe('');
		expect(osName('custom')).toBe('custom');
	});
});

describe('isRunning', () => {
	it('counts every state with a live QEMU process', () => {
		for (const s of ['running', 'paused', 'blocked', 'pmsuspended']) expect(isRunning(s)).toBe(true);
		for (const s of ['shutoff', 'crashed', 'shutdown', '']) expect(isRunning(s)).toBe(false);
	});
	it('has binary size units', () => {
		expect(GiB).toBe(1024 * MiB);
	});
});
