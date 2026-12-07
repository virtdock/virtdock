import { describe, expect, it } from 'vitest';
import { presets } from './presets';

describe('OS presets', () => {
	it('have unique ids and sane resources', () => {
		expect(new Set(presets.map((p) => p.id)).size).toBe(presets.length);
		for (const p of presets) {
			expect(p.vcpus, p.id).toBeGreaterThanOrEqual(1);
			expect(p.memGiB, p.id).toBeGreaterThanOrEqual(0.5);
			expect(p.diskGiB, p.id).toBeGreaterThanOrEqual(4);
			if (p.osinfo) expect(p.osinfo, p.id).toMatch(/^https?:\/\/\S+$/);
		}
	});
	it('only ask for Secure Boot together with UEFI', () => {
		for (const p of presets.filter((p) => p.secureBoot)) expect(p.efi, p.id).toBe(true);
	});
	it('meet the Windows 11 requirements', () => {
		const w = presets.find((p) => p.id === 'win11');
		expect(w).toMatchObject({ efi: true, secureBoot: true, tpm: true });
		expect(w!.memGiB).toBeGreaterThanOrEqual(4);
		expect(w!.diskGiB).toBeGreaterThanOrEqual(64);
	});
});
