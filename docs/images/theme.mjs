// Makes the README diagrams follow GitHub's light and dark themes.
//
//   node docs/images/theme.mjs
//
// For every *.excalidraw.svg next to this script it
//   - removes the white background, so the light diagram is transparent
//     (the file stays editable in Excalidraw), and
//   - writes <name>.dark.svg: the same drawing recoloured the way
//     Excalidraw's dark mode does it (invert 93%, then hue-rotate 180°).
//
// Run it again after editing a diagram. The README picks the variant with
// <picture> and prefers-color-scheme.
import { readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const dir = dirname(fileURLToPath(import.meta.url));

// CSS invert(0.93) followed by hue-rotate(180deg), on sRGB channels 0..1.
function darken(hex) {
	let h = hex.slice(1);
	if (h.length === 3) h = [...h].map((c) => c + c).join('');
	const [r, g, b] = [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255);
	const inv = (c) => 0.93 * (1 - c) + 0.07 * c;
	const [ir, ig, ib] = [inv(r), inv(g), inv(b)];
	const rot = [
		[-0.574, 1.43, 0.144],
		[0.426, 0.43, 0.144],
		[0.426, 1.43, -0.856]
	].map(([a, b2, c]) => a * ir + b2 * ig + c * ib);
	const out = rot.map((c) => Math.round(Math.min(1, Math.max(0, c)) * 255).toString(16).padStart(2, '0'));
	return '#' + out.join('');
}

// The full-size background rectangle Excalidraw puts first.
const background = /<rect x="0" y="0" width="[\d.]+" height="[\d.]+" fill="#ffffff"><\/rect>/;

for (const name of readdirSync(dir).filter((f) => f.endsWith('.excalidraw.svg'))) {
	const file = join(dir, name);
	const light = readFileSync(file, 'utf8').replace(background, '');
	writeFileSync(file, light);

	// Masks (the gaps behind arrow labels) work on luminance: leave them be.
	// The embedded Excalidraw scene is dropped; edit the light file instead.
	const dark = light
		.replace(/<metadata>[\s\S]*?<\/metadata>/, '')
		.split(/(<mask[\s\S]*?<\/mask>)/)
		.map((part) => (part.startsWith('<mask') ? part : part.replace(/(fill|stroke)="(#[0-9a-fA-F]{3}|#[0-9a-fA-F]{6})"/g, (_, attr, c) => `${attr}="${darken(c)}"`)))
		.join('');
	const out = join(dir, name.replace('.excalidraw.svg', '.dark.svg'));
	writeFileSync(out, dark);
	console.log(`${name}: transparent; wrote ${out.slice(dir.length + 1)}`);
}
