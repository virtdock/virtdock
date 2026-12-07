import { describe, expect, it } from 'vitest';
import { LOGO_VIEWBOX, logoShapes, logoSVG } from './brand';

describe('logo', () => {
	it('uses the given colours', () => {
		const s = logoShapes('#123456', '#abcdef');
		expect(s).toContain('fill="#123456"');
		expect(s).toContain('stroke="#123456"');
		expect(s).toContain('fill="#abcdef"');
	});
	it('is a standalone SVG without a background by default', () => {
		const svg = logoSVG('#000', '#fff');
		expect(svg.startsWith('<svg xmlns="http://www.w3.org/2000/svg"')).toBe(true);
		expect(svg).toContain(`viewBox="${LOGO_VIEWBOX}"`);
		expect(svg).not.toContain('<g ');
	});
	it('insets the mark on a tile for app icons', () => {
		const svg = logoSVG('#000', '#fff', { background: '#0f1723', inset: 0.25 });
		expect(svg).toContain('<rect width="32" height="32" rx="7" fill="#0f1723"/>');
		expect(svg).toContain('translate(8 8) scale(0.5)');
	});
});
