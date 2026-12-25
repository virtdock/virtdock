import { describe, expect, it } from 'vitest';
import { getScheme, listSchemes, variantVars, type Variant } from './themes';

// WCAG 2 relative luminance and contrast ratio.
function luminance(hex: string): number {
	const m = /^#([0-9a-f]{6})$/i.exec(hex);
	if (!m) throw new Error(`not a #rrggbb colour: ${hex}`);
	const [r, g, b] = [0, 2, 4].map((i) => {
		const c = parseInt(m[1].slice(i, i + 2), 16) / 255;
		return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
	});
	return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}
function contrast(a: string, b: string): number {
	const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
	return (x + 0.05) / (y + 0.05);
}

const variants = listSchemes().flatMap((s) => (['dark', 'light'] as const).map((m) => [`${s.id}/${m}`, s[m]] as [string, Variant]));

describe('colour schemes', () => {
	it('have unique ids', () => {
		const ids = listSchemes().map((s) => s.id);
		expect(new Set(ids).size).toBe(ids.length);
	});

	it('fall back to the first scheme for unknown ids', () => {
		expect(getScheme('nope').id).toBe(listSchemes()[0].id);
	});

	it.each(variants)('%s defines every token', (_, v) => {
		const { '--backdrop': backdrop, ...vars } = variantVars(v);
		expect(backdrop).toMatch(/^(none|radial-gradient\(.+\))$/);
		expect(Object.keys(vars)).toHaveLength(13);
		for (const [k, val] of Object.entries(vars)) expect(val, k).toMatch(/^(#[0-9a-f]{6}|rgba?\(.+\))$/i);
	});

	// WCAG AA: 4.5:1 for body text; 3:1 for UI components and large text.
	it.each(variants)('%s has readable text', (_, v) => {
		expect(contrast(v.text, v.bg)).toBeGreaterThanOrEqual(4.5);
		expect(contrast(v.text, v.surface)).toBeGreaterThanOrEqual(4.5);
		expect(contrast(v.muted, v.surface)).toBeGreaterThanOrEqual(4.5);
		expect(contrast(v.sidebarFg, v.sidebarBg)).toBeGreaterThanOrEqual(4.5);
		expect(contrast(v.accentFg, v.accent)).toBeGreaterThanOrEqual(3);
		// Links on cards, muted text on the page, section labels in the sidebar.
		expect(contrast(v.accent, v.surface)).toBeGreaterThanOrEqual(4.5);
		expect(contrast(v.muted, v.bg)).toBeGreaterThanOrEqual(4.5);
		expect(contrast(v.sidebarMuted, v.sidebarBg)).toBeGreaterThanOrEqual(4.5);
	});
});
