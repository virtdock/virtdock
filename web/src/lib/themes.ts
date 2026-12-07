// Theme registry. A theme is a *colour scheme* with a dark and a light
// variant; the user picks a scheme and a mode (dark / light / system)
// independently. Plugins can add schemes with registerScheme().
//
// Every variant defines the same CSS custom properties (see TOKENS) which are
// applied to <html>. Chart series and status colours are deliberately NOT
// part of a scheme: they are a validated, colour-blind safe set shared by all
// schemes (see app.css), so a series never changes meaning between themes.

export type Mode = 'dark' | 'light';
export type ModePref = Mode | 'system';

export interface Variant {
	bg: string; // page background
	surface: string; // cards
	surface2: string; // inputs, hover, table header
	border: string;
	text: string;
	muted: string;
	accent: string;
	accentFg: string; // text on accent
	sidebarBg: string;
	sidebarFg: string;
	sidebarMuted: string;
	sidebarActive: string;
	sidebarBorder: string;
}

export interface Scheme {
	id: string;
	name: string;
	dark: Variant;
	light: Variant;
}

const schemes: Scheme[] = [
	{
		id: 'ocean',
		name: 'Ocean',
		dark: {
			bg: '#0f1723', surface: '#16202e', surface2: '#1d2939', border: '#26344a',
			text: '#e6edf6', muted: '#93a1b5', accent: '#4c8dff', accentFg: '#ffffff',
			sidebarBg: '#0b121c', sidebarFg: '#d5deea', sidebarMuted: '#7d8ba1',
			sidebarActive: 'rgba(76,141,255,0.16)', sidebarBorder: '#1a2433'
		},
		light: {
			bg: '#f3f5f9', surface: '#ffffff', surface2: '#f1f4f8', border: '#e1e6ee',
			text: '#1b2433', muted: '#5f6b7d', accent: '#206bc4', accentFg: '#ffffff',
			sidebarBg: '#182433', sidebarFg: '#e3e9f1', sidebarMuted: '#8a98ad',
			sidebarActive: 'rgba(255,255,255,0.08)', sidebarBorder: '#223147'
		}
	},
	{
		id: 'graphite',
		name: 'Graphite',
		dark: {
			bg: '#111111', surface: '#191919', surface2: '#222222', border: '#2e2e2e',
			text: '#efefef', muted: '#9c9c9c', accent: '#2dd4bf', accentFg: '#062b26',
			sidebarBg: '#0b0b0b', sidebarFg: '#e4e4e4', sidebarMuted: '#8a8a8a',
			sidebarActive: 'rgba(45,212,191,0.14)', sidebarBorder: '#1c1c1c'
		},
		light: {
			bg: '#f7f7f7', surface: '#ffffff', surface2: '#f2f2f2', border: '#e4e4e4',
			text: '#191919', muted: '#666666', accent: '#0f766e', accentFg: '#ffffff',
			sidebarBg: '#ffffff', sidebarFg: '#2a2a2a', sidebarMuted: '#777777',
			sidebarActive: 'rgba(15,118,110,0.10)', sidebarBorder: '#e8e8e8'
		}
	},
	{
		id: 'forest',
		name: 'Forest',
		dark: {
			bg: '#0d1411', surface: '#141f1a', surface2: '#1b2922', border: '#25362d',
			text: '#e4efe8', muted: '#8fa597', accent: '#4ade80', accentFg: '#052e16',
			sidebarBg: '#09100d', sidebarFg: '#d6e6dc', sidebarMuted: '#7b9384',
			sidebarActive: 'rgba(74,222,128,0.14)', sidebarBorder: '#16211b'
		},
		light: {
			bg: '#f3f7f4', surface: '#ffffff', surface2: '#eef4f0', border: '#dce7e0',
			text: '#16241c', muted: '#5a6d61', accent: '#15803d', accentFg: '#ffffff',
			sidebarBg: '#14281d', sidebarFg: '#e1eee6', sidebarMuted: '#89a493',
			sidebarActive: 'rgba(255,255,255,0.08)', sidebarBorder: '#1d3628'
		}
	},
	{
		id: 'sunset',
		name: 'Sunset',
		dark: {
			bg: '#15110e', surface: '#201a16', surface2: '#2a221d', border: '#3a2f28',
			text: '#f3ebe5', muted: '#a8998e', accent: '#fb923c', accentFg: '#2b1203',
			sidebarBg: '#0f0c0a', sidebarFg: '#eadfd6', sidebarMuted: '#94857a',
			sidebarActive: 'rgba(251,146,60,0.14)', sidebarBorder: '#1e1814'
		},
		light: {
			bg: '#faf6f3', surface: '#ffffff', surface2: '#f6f0eb', border: '#ece2da',
			text: '#2a1d14', muted: '#6e5d51', accent: '#c2410c', accentFg: '#ffffff',
			sidebarBg: '#ffffff', sidebarFg: '#3a2a1f', sidebarMuted: '#8a776a',
			sidebarActive: 'rgba(194,65,12,0.09)', sidebarBorder: '#efe5dd'
		}
	},
	{
		id: 'grape',
		name: 'Grape',
		dark: {
			bg: '#12101a', surface: '#1b1827', surface2: '#242033', border: '#322c45',
			text: '#ece9f6', muted: '#a29bb8', accent: '#a78bfa', accentFg: '#1e1038',
			sidebarBg: '#0d0b13', sidebarFg: '#e0dbf0', sidebarMuted: '#8c84a3',
			sidebarActive: 'rgba(167,139,250,0.16)', sidebarBorder: '#1a1724'
		},
		light: {
			bg: '#f6f5fb', surface: '#ffffff', surface2: '#f2f0f9', border: '#e4e0f0',
			text: '#1f1a2e', muted: '#635c78', accent: '#6d28d9', accentFg: '#ffffff',
			sidebarBg: '#221a3a', sidebarFg: '#e8e3f7', sidebarMuted: '#9d93bb',
			sidebarActive: 'rgba(255,255,255,0.09)', sidebarBorder: '#2d2449'
		}
	}
];

export const DEFAULT_SCHEME = 'ocean';
export const DEFAULT_MODE: ModePref = 'dark';

export function registerScheme(s: Scheme) {
	const i = schemes.findIndex((x) => x.id === s.id);
	if (i >= 0) schemes[i] = s;
	else schemes.push(s);
}

export function listSchemes(): readonly Scheme[] {
	return schemes;
}

export function getScheme(id: string): Scheme {
	return schemes.find((s) => s.id === id) ?? schemes[0];
}

const TOKENS: Record<keyof Variant, string> = {
	bg: '--bg',
	surface: '--surface',
	surface2: '--surface-2',
	border: '--border',
	text: '--text',
	muted: '--text-muted',
	accent: '--accent',
	accentFg: '--accent-fg',
	sidebarBg: '--sidebar-bg',
	sidebarFg: '--sidebar-fg',
	sidebarMuted: '--sidebar-muted',
	sidebarActive: '--sidebar-active',
	sidebarBorder: '--sidebar-border'
};

/** CSS variable map for a variant, cached so app.html can apply it pre-paint. */
export function variantVars(v: Variant): Record<string, string> {
	const out: Record<string, string> = {};
	for (const [k, css] of Object.entries(TOKENS)) out[css] = v[k as keyof Variant];
	return out;
}
