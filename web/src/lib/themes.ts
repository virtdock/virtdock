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
	/** CSS background-image painted over `bg`, behind the page. Keep it subtle: text sits on it. */
	backdrop?: string;
}

export interface Scheme {
	id: string;
	name: string;
	dark: Variant;
	light: Variant;
}

/** Two soft lights: `a` in the top right corner, `b` along the bottom. */
function glow(a: string, b: string, alpha: number): string {
	const pct = `${Math.round(alpha * 100)}%`;
	const light = (c: string, size: string, at: string) => `radial-gradient(${size} at ${at}, color-mix(in srgb, ${c} ${pct}, transparent), transparent 70%)`;
	return `${light(a, '60rem 40rem', '100% 0%')}, ${light(b, '50rem 40rem', '20% 100%')}`;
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
			sidebarBg: '#ffffff', sidebarFg: '#2a2a2a', sidebarMuted: '#707070',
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
			sidebarBg: '#ffffff', sidebarFg: '#3a2a1f', sidebarMuted: '#7d6b5f',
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
	},
	{
		id: 'synthwave',
		name: 'Synthwave',
		dark: {
			bg: '#170f2e', surface: '#21173f', surface2: '#2c1f52', border: '#46307a',
			text: '#f6eeff', muted: '#b3a3d6', accent: '#ff6ad5', accentFg: '#2b0620',
			sidebarBg: '#110a24', sidebarFg: '#eadfff', sidebarMuted: '#9a88c4',
			sidebarActive: 'rgba(255,106,213,0.16)', sidebarBorder: '#2a1c4d',
			backdrop: glow('#ff2e97', '#22d3ee', 0.20)
		},
		light: {
			bg: '#fdf2fb', surface: '#ffffff', surface2: '#faeaf7', border: '#f0d3ea',
			text: '#2c1138', muted: '#74557f', accent: '#b5179e', accentFg: '#ffffff',
			sidebarBg: '#2d1150', sidebarFg: '#f7e6ff', sidebarMuted: '#b79ad0',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#43206f',
			backdrop: glow('#ff5fc4', '#38bdf8', 0.20)
		}
	},
	{
		id: 'cyberpunk',
		name: 'Cyberpunk',
		dark: {
			bg: '#0a0b10', surface: '#13151d', surface2: '#1c1f2a', border: '#323646',
			text: '#f2f5e9', muted: '#9ea3b0', accent: '#f5e623', accentFg: '#1b1900',
			sidebarBg: '#060709', sidebarFg: '#f0eecb', sidebarMuted: '#8b8f7a',
			sidebarActive: 'rgba(245,230,35,0.16)', sidebarBorder: '#22242e',
			backdrop: glow('#00e5ff', '#ff0055', 0.14)
		},
		light: {
			bg: '#f6f6ee', surface: '#ffffff', surface2: '#f1f1e4', border: '#dddcc6',
			text: '#17181c', muted: '#5d5f68', accent: '#00707f', accentFg: '#ffffff',
			sidebarBg: '#15161c', sidebarFg: '#f5e623', sidebarMuted: '#9c9d8c',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#2a2c36',
			backdrop: glow('#fde047', '#22d3ee', 0.24)
		}
	},
	{
		id: 'aurora',
		name: 'Aurora',
		dark: {
			bg: '#071a20', surface: '#0e252d', surface2: '#15323b', border: '#21474f',
			text: '#e4f7f5', muted: '#8fb3b4', accent: '#3ee6b0', accentFg: '#032b20',
			sidebarBg: '#051317', sidebarFg: '#d3eeea', sidebarMuted: '#7b9fa0',
			sidebarActive: 'rgba(62,230,176,0.16)', sidebarBorder: '#11292f',
			backdrop: glow('#22e6a8', '#8b5cf6', 0.18)
		},
		light: {
			bg: '#eef8f7', surface: '#ffffff', surface2: '#e8f4f2', border: '#cfe5e2',
			text: '#0f2b2e', muted: '#4d6a6c', accent: '#0b7a6b', accentFg: '#ffffff',
			sidebarBg: '#0d3136', sidebarFg: '#dcf5f1', sidebarMuted: '#86adad',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#18464c',
			backdrop: glow('#5eead4', '#a78bfa', 0.26)
		}
	},
	{
		id: 'tokyo',
		name: 'Tokyo Night',
		dark: {
			bg: '#1a1b26', surface: '#212331', surface2: '#2a2d3f', border: '#3a3f58',
			text: '#d5dcfb', muted: '#9aa3c9', accent: '#7aa2f7', accentFg: '#11162a',
			sidebarBg: '#15161f', sidebarFg: '#c5cdf0', sidebarMuted: '#848cb0',
			sidebarActive: 'rgba(122,162,247,0.16)', sidebarBorder: '#262838',
			backdrop: glow('#7aa2f7', '#bb9af7', 0.12)
		},
		light: {
			bg: '#e6e8f1', surface: '#f7f8fc', surface2: '#eceef6', border: '#cfd3e4',
			text: '#2a3056', muted: '#575e82', accent: '#2f56b5', accentFg: '#ffffff',
			sidebarBg: '#d8dbe9', sidebarFg: '#2f3557', sidebarMuted: '#555c80',
			sidebarActive: 'rgba(47,86,181,0.10)', sidebarBorder: '#c5c9dc',
			backdrop: glow('#7aa2f7', '#bb9af7', 0.16)
		}
	},
	{
		id: 'nord',
		name: 'Nord',
		dark: {
			bg: '#2e3440', surface: '#373e4c', surface2: '#414a5a', border: '#4f596b',
			text: '#eceff4', muted: '#b4bdcc', accent: '#88c0d0', accentFg: '#1d2833',
			sidebarBg: '#272c36', sidebarFg: '#e0e5ee', sidebarMuted: '#97a2b5',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#363d4a'
		},
		light: {
			bg: '#eceff4', surface: '#ffffff', surface2: '#f0f3f8', border: '#d8dee9',
			text: '#2e3440', muted: '#59647a', accent: '#3f6796', accentFg: '#ffffff',
			sidebarBg: '#3b4252', sidebarFg: '#e5e9f0', sidebarMuted: '#a9b4c7',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#4c566a'
		}
	},
	{
		id: 'dracula',
		name: 'Dracula',
		dark: {
			bg: '#22232e', surface: '#2b2d3b', surface2: '#363848', border: '#4a4d63',
			text: '#f8f8f2', muted: '#abb0cb', accent: '#bd93f9', accentFg: '#1e1233',
			sidebarBg: '#1a1b24', sidebarFg: '#ededf2', sidebarMuted: '#9196b3',
			sidebarActive: 'rgba(189,147,249,0.16)', sidebarBorder: '#2e303f',
			backdrop: glow('#bd93f9', '#ff79c6', 0.10)
		},
		light: {
			bg: '#f8f6fc', surface: '#ffffff', surface2: '#f3effa', border: '#e1d9ef',
			text: '#282a36', muted: '#625d78', accent: '#7c3fc4', accentFg: '#ffffff',
			sidebarBg: '#282a36', sidebarFg: '#f8f8f2', sidebarMuted: '#a2a7c4',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#3a3d50',
			backdrop: glow('#bd93f9', '#ff79c6', 0.16)
		}
	},
	{
		id: 'mocha',
		name: 'Mocha',
		dark: {
			bg: '#1e1e2e', surface: '#262637', surface2: '#313244', border: '#434559',
			text: '#dce3fa', muted: '#a9b0cb', accent: '#f5c2e7', accentFg: '#35182d',
			sidebarBg: '#181825', sidebarFg: '#cdd6f4', sidebarMuted: '#8c92b0',
			sidebarActive: 'rgba(245,194,231,0.16)', sidebarBorder: '#292a3b'
		},
		light: {
			bg: '#eff1f5', surface: '#fbfcfe', surface2: '#e9ecf2', border: '#d0d5df',
			text: '#3c3f57', muted: '#5f6279', accent: '#8839ef', accentFg: '#ffffff',
			sidebarBg: '#e2e6ed', sidebarFg: '#43465f', sidebarMuted: '#62667f',
			sidebarActive: 'rgba(136,57,239,0.10)', sidebarBorder: '#cdd2dd'
		}
	},
	{
		id: 'gruvbox',
		name: 'Gruvbox',
		dark: {
			bg: '#282828', surface: '#32302f', surface2: '#3c3836', border: '#504945',
			text: '#fbf1c7', muted: '#bdae93', accent: '#fabd2f', accentFg: '#2b2000',
			sidebarBg: '#1d2021', sidebarFg: '#ebdbb2', sidebarMuted: '#a89984',
			sidebarActive: 'rgba(250,189,47,0.16)', sidebarBorder: '#32302f'
		},
		light: {
			bg: '#f4e8c1', surface: '#fcf5d8', surface2: '#f3e7bf', border: '#dccda0',
			text: '#3c3836', muted: '#6b5e53', accent: '#a3410a', accentFg: '#ffffff',
			sidebarBg: '#3c3836', sidebarFg: '#fbf1c7', sidebarMuted: '#bdae93',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#504945'
		}
	},
	{
		id: 'sakura',
		name: 'Sakura',
		dark: {
			bg: '#1f151b', surface: '#2a1d25', surface2: '#362630', border: '#4c3644',
			text: '#fbeaf1', muted: '#c0a2b0', accent: '#ff9ec4', accentFg: '#3a0d20',
			sidebarBg: '#181015', sidebarFg: '#f3dde7', sidebarMuted: '#a88a98',
			sidebarActive: 'rgba(255,158,196,0.16)', sidebarBorder: '#2c1e26',
			backdrop: glow('#ff7eb0', '#fda4af', 0.13)
		},
		light: {
			bg: '#fff3f7', surface: '#ffffff', surface2: '#fdecf2', border: '#f5d5e1',
			text: '#3b1a29', muted: '#7d5667', accent: '#c2255c', accentFg: '#ffffff',
			sidebarBg: '#ffe6ee', sidebarFg: '#52233a', sidebarMuted: '#8a5a6f',
			sidebarActive: 'rgba(194,37,92,0.10)', sidebarBorder: '#f7cfdd',
			backdrop: glow('#fb7eaa', '#fbcfe8', 0.24)
		}
	},
	{
		id: 'matrix',
		name: 'Matrix',
		dark: {
			bg: '#030a05', surface: '#08130b', surface2: '#0e1e12', border: '#1a3a22',
			text: '#c9ffd6', muted: '#74b487', accent: '#00ff66', accentFg: '#002b10',
			sidebarBg: '#010502', sidebarFg: '#a9f5bb', sidebarMuted: '#5f9a70',
			sidebarActive: 'rgba(0,255,102,0.16)', sidebarBorder: '#0f2415',
			backdrop: glow('#00ff66', '#00a844', 0.09)
		},
		light: {
			bg: '#eff7f0', surface: '#ffffff', surface2: '#e7f2e9', border: '#c9e0ce',
			text: '#06240f', muted: '#46664f', accent: '#007a33', accentFg: '#ffffff',
			sidebarBg: '#04140a', sidebarFg: '#9df5b4', sidebarMuted: '#6aa67b',
			sidebarActive: 'rgba(255,255,255,0.10)', sidebarBorder: '#0d2e18'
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

const TOKENS: Record<keyof Omit<Variant, 'backdrop'>, string> = {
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
	for (const [k, css] of Object.entries(TOKENS)) out[css] = v[k as keyof typeof TOKENS];
	// Always set, so switching to a scheme without one clears it.
	out['--backdrop'] = v.backdrop ?? 'none';
	return out;
}
