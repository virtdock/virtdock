// The virtdock mark: two stacked hosts, the upper one active (filled).
// This is the single source of the logo's geometry. The Logo component
// draws it with live theme colours; the favicon and app icons in static/
// are rendered from logoSVG() (see scripts/icons.mjs).

export const LOGO_VIEWBOX = '0 0 32 32';

/** Inner SVG markup of the mark (32×32 units). */
export function logoShapes(accent: string, accentFg: string): string {
	return (
		`<rect x="3" y="5" width="26" height="9" rx="2.5" fill="${accent}"/>` +
		`<rect x="4" y="19" width="24" height="7" rx="2" fill="none" stroke="${accent}" stroke-width="2"/>` +
		`<circle cx="8" cy="9.5" r="1.6" fill="${accentFg}"/>` +
		`<circle cx="8" cy="22.5" r="1.6" fill="${accent}"/>`
	);
}

/**
 * A standalone SVG document of the mark. With `background`, the mark sits
 * on a rounded tile (for app icons, which need an opaque square); `inset`
 * is the margin around the mark as a fraction of the size.
 */
export function logoSVG(accent: string, accentFg: string, opts: { background?: string; inset?: number } = {}): string {
	const { background, inset = 0 } = opts;
	if (!background) {
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="${LOGO_VIEWBOX}">${logoShapes(accent, accentFg)}</svg>`;
	}
	const scale = 1 - 2 * inset;
	const offset = 32 * inset;
	return (
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="${LOGO_VIEWBOX}">` +
		`<rect width="32" height="32" rx="7" fill="${background}"/>` +
		`<g transform="translate(${offset} ${offset}) scale(${scale})">${logoShapes(accent, accentFg)}</g>` +
		`</svg>`
	);
}

/** Point the page's favicon at the mark in the given colours. */
export function setFavicon(accent: string, accentFg: string) {
	const href = 'data:image/svg+xml,' + encodeURIComponent(logoSVG(accent, accentFg));
	let link = document.querySelector<HTMLLinkElement>('link[rel="icon"][type="image/svg+xml"]');
	if (!link) {
		link = document.createElement('link');
		link.rel = 'icon';
		link.type = 'image/svg+xml';
		document.head.appendChild(link);
	}
	if (link.href !== href) link.href = href;
}
