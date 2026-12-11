import { goto } from '$app/navigation';
import { api, type Job, type NodeSummary, type PluginManifest, type Role, type User } from '../api';
import { live } from '../stores/live.svelte';
import { session } from '../stores/session.svelte';
import { theme } from '../stores/theme.svelte';
import { toasts, type ToastKind } from '../stores/toast.svelte';

/**
 * The API a runtime plugin's UI module gets. It is deliberately small and
 * framework-free, so plugins can bundle their own Svelte (or anything else)
 * without sharing virtdock's internals. Documented in docs/plugins.md;
 * bump `version` when it changes incompatibly.
 */
export interface PluginHost {
	version: 1;
	plugin: { id: string; name: string; version: string };
	/** The signed-in user. */
	readonly user: User | null;
	/** Whether the user has at least this role. */
	can(role: Role): boolean;
	/** virtdock's own API, with absolute paths such as /api/nodes. */
	api: Http;
	/** The plugin's backend: paths are relative to /api/plugins/<id>. */
	backend: Http;
	/** Current state; subscribe() to follow changes. */
	readonly nodes: NodeSummary[];
	readonly jobs: Job[];
	/** Calls fn now and whenever nodes or jobs change; returns an unsubscribe function. */
	subscribe(fn: (s: { nodes: NodeSummary[]; jobs: Job[] }) => void): () => void;
	navigate(href: string): void;
	toast(kind: ToastKind, message: string): void;
	/** "light" or "dark"; the page's CSS variables already follow it. */
	readonly theme: 'light' | 'dark';
}

interface Http {
	get<T = unknown>(path: string): Promise<T>;
	post<T = unknown>(path: string, body?: unknown): Promise<T>;
	put<T = unknown>(path: string, body?: unknown): Promise<T>;
	del<T = unknown>(path: string): Promise<T>;
}

/** What a plugin's UI module exports as default. */
export interface PluginModule {
	mount(
		target: HTMLElement,
		ctx: {
			kind: 'page' | 'nodeTab' | 'widget';
			/** The page path, tab id or widget id from plugin.json. */
			id: string;
			props: { node?: NodeSummary };
			host: PluginHost;
		}
	): { update?(props: { node?: NodeSummary }): void; destroy?(): void } | void;
}

export function makeHost(p: PluginManifest): PluginHost {
	const base = `/api/plugins/${encodeURIComponent(p.id)}`;
	const rel = (path: string) => base + (path.startsWith('/') ? path : '/' + path);
	return {
		version: 1,
		plugin: { id: p.id, name: p.name, version: p.version },
		get user() {
			return session.user;
		},
		can: (role) => session.can(role),
		api: { get: api.get, post: api.post, put: api.put, del: api.del },
		backend: {
			get: (path) => api.get(rel(path)),
			post: (path, body) => api.post(rel(path), body),
			put: (path, body) => api.put(rel(path), body),
			del: (path) => api.del(rel(path))
		},
		get nodes() {
			return $state.snapshot(live.nodes) as NodeSummary[];
		},
		get jobs() {
			return $state.snapshot(live.jobs) as Job[];
		},
		subscribe(fn) {
			return $effect.root(() => {
				$effect(() => {
					fn({ nodes: $state.snapshot(live.nodes) as NodeSummary[], jobs: $state.snapshot(live.jobs) as Job[] });
				});
			});
		},
		navigate: (href) => goto(href),
		toast: (kind, message) => toasts.push(kind, message),
		get theme() {
			return theme.resolved;
		}
	};
}

// Each module is loaded once per version; a new version has a new URL.
// Plain caches, not reactive state.
// eslint-disable-next-line svelte/prefer-svelte-reactivity
const modules = new Map<string, Promise<PluginModule>>();
// eslint-disable-next-line svelte/prefer-svelte-reactivity
const styles = new Set<string>();

export function loadModule(p: PluginManifest): Promise<PluginModule> {
	if (!p.ui || !p.assets) return Promise.reject(new Error(`${p.name} has no UI`));
	for (const s of p.ui.styles ?? []) {
		const href = p.assets + s;
		if (styles.has(href)) continue;
		styles.add(href);
		const link = document.createElement('link');
		link.rel = 'stylesheet';
		link.href = href;
		link.dataset.plugin = p.id;
		document.head.append(link);
	}
	const url = p.assets + p.ui.module;
	let m = modules.get(url);
	if (!m) {
		m = import(/* @vite-ignore */ url).then((mod) => {
			const def = (mod.default ?? mod) as PluginModule;
			if (typeof def?.mount !== 'function') throw new Error(`${p.name}: the UI module has no mount() function`);
			return def;
		});
		m.catch(() => modules.delete(url));
		modules.set(url, m);
	}
	return m;
}
