import { browser } from '$app/env';
import { setFavicon } from '../brand';
import { DEFAULT_MODE, DEFAULT_SCHEME, getScheme, variantVars, type Mode, type ModePref } from '../themes';

const KEY = 'virtdock.theme';
const CACHE = 'virtdock.theme.vars'; // read by the inline script in app.html

interface Saved {
	mode: ModePref;
	scheme: string;
}

function load(): Saved {
	if (!browser) return { mode: DEFAULT_MODE, scheme: DEFAULT_SCHEME };
	try {
		const s = JSON.parse(localStorage.getItem(KEY) ?? '{}');
		return { mode: s.mode ?? DEFAULT_MODE, scheme: s.scheme ?? DEFAULT_SCHEME };
	} catch {
		return { mode: DEFAULT_MODE, scheme: DEFAULT_SCHEME };
	}
}

class ThemeState {
	mode = $state<ModePref>(DEFAULT_MODE);
	scheme = $state(DEFAULT_SCHEME);
	systemDark = $state(true);

	/** The mode actually in effect. */
	resolved: Mode = $derived(this.mode === 'system' ? (this.systemDark ? 'dark' : 'light') : this.mode);

	init() {
		const s = load();
		this.mode = s.mode;
		this.scheme = s.scheme;
		const mq = matchMedia('(prefers-color-scheme: dark)');
		this.systemDark = mq.matches;
		mq.addEventListener('change', (e) => (this.systemDark = e.matches));
		$effect.root(() => {
			$effect(() => this.apply());
		});
	}

	set(mode: ModePref, scheme = this.scheme) {
		this.mode = mode;
		this.scheme = scheme;
		localStorage.setItem(KEY, JSON.stringify({ mode, scheme }));
	}

	toggle() {
		this.set(this.resolved === 'dark' ? 'light' : 'dark');
	}

	private apply() {
		const variant = getScheme(this.scheme)[this.resolved];
		const vars = variantVars(variant);
		const root = document.documentElement;
		root.dataset.theme = this.resolved;
		root.dataset.scheme = this.scheme;
		for (const [k, v] of Object.entries(vars)) root.style.setProperty(k, v);
		document.querySelector('meta[name="theme-color"]')?.setAttribute('content', variant.bg);
		// The tab icon follows the colour scheme, like the logo in the sidebar.
		setFavicon(variant.accent, variant.accentFg);
		localStorage.setItem(CACHE, JSON.stringify({ theme: this.resolved, vars }));
	}
}

export const theme = new ThemeState();
