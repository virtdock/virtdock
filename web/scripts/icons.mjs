// Regenerates the static icons from the logo in src/lib/brand.ts:
//
//   node scripts/icons.mjs            (from web/)
//
// SVGs are written directly; PNGs are rasterised with headless Chrome
// (set CHROME to its binary if it is not in the default location).
import { execFileSync } from 'node:child_process';
import { existsSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { logoSVG } from '../src/lib/brand.ts';

// Default (dark) scheme colours; at runtime the favicon follows the theme.
const ACCENT = '#4c8dff';
const ACCENT_FG = '#ffffff';
const TILE = '#0f1723';

const out = new URL('../static/', import.meta.url).pathname;
const docs = new URL('../../docs/', import.meta.url).pathname;

const mark = logoSVG(ACCENT, ACCENT_FG);
const tile = logoSVG(ACCENT, ACCENT_FG, { background: TILE, inset: 0.16 });
// Maskable icons may be cropped to a circle: keep the mark in the inner 60%.
const maskable = logoSVG(ACCENT, ACCENT_FG, { background: TILE, inset: 0.24 }).replace('rx="7"', 'rx="0"');

writeFileSync(join(out, 'favicon.svg'), mark + '\n');
writeFileSync(join(docs, 'logo.svg'), mark + '\n');
writeFileSync(join(docs, 'icon.svg'), tile + '\n');

const chrome =
	process.env.CHROME ??
	['/Applications/Google Chrome.app/Contents/MacOS/Google Chrome', '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser'].find(existsSync);
if (!chrome) {
	console.error('Chrome not found (set CHROME); wrote the SVGs only.');
	process.exit(1);
}

const tmp = mkdtempSync(join(tmpdir(), 'virtdock-icons-'));
function png(svg, size, file) {
	const page = join(tmp, 'icon.html');
	writeFileSync(page, `<html><body style="margin:0;background:transparent">${svg.replace('<svg ', `<svg width="${size}" height="${size}" `)}</body></html>`);
	execFileSync(chrome, ['--headless', '--disable-gpu', '--hide-scrollbars', '--default-background-color=00000000', `--window-size=${size},${size}`, `--screenshot=${join(out, file)}`, `file://${page}`], { stdio: 'ignore' });
}
png(mark, 32, 'favicon-32.png');
png(tile, 180, 'apple-touch-icon.png');
png(tile, 192, 'icon-192.png');
png(tile, 512, 'icon-512.png');
png(maskable, 512, 'icon-maskable-512.png');
rmSync(tmp, { recursive: true });
console.log('icons written to', out, 'and', docs);
