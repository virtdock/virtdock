import { api, type PluginManifest } from '../api';
import { registry } from './registry.svelte';
import RemoteMount from './RemoteMount.svelte';

/**
 * Registers the UI of plugins installed at runtime (GET /api/plugins) and
 * keeps it in step when plugins are installed, updated, enabled or removed.
 */
class RuntimePlugins {
	list = $state<PluginManifest[]>([]);
	private loading?: Promise<void>;

	load(): Promise<void> {
		this.loading ??= this.fetch().finally(() => (this.loading = undefined));
		return this.loading;
	}

	private async fetch() {
		let all: PluginManifest[];
		try {
			all = await api.plugins();
		} catch {
			return;
		}
		const next = all.filter((p) => p.runtime && p.ui);
		const key = (p: PluginManifest) => `${p.id}@${p.version}`;
		const was = new Set(this.list.map(key));
		const now = new Set(next.map(key));
		for (const p of this.list) if (!now.has(key(p))) registry.drop(p.id);
		for (const p of next) if (!was.has(key(p))) register(p);
		this.list = next;
	}
}

function register(p: PluginManifest) {
	const ui = p.ui!;
	const ctx = registry.context();
	registry.plugins = [...registry.plugins.filter((x) => x.id !== p.id), { id: p.id, name: p.name }];
	for (const n of ui.nav ?? []) {
		ctx.addNavItem({
			id: `${p.id}:${n.id}`,
			label: n.label,
			href: n.path.startsWith('/') ? n.path : `/plugins/${n.path}`,
			icon: n.icon ?? 'plug',
			order: n.order ?? 60,
			// Plugins get their own section, apart from virtdock's own pages.
			section: 'Plugins',
			owner: p.id,
			role: n.role
		});
	}
	for (const pg of ui.pages ?? []) {
		ctx.addPage({ path: pg.path, title: pg.title, component: RemoteMount, props: { plugin: p, kind: 'page', id: pg.path }, owner: p.id, role: pg.role });
	}
	for (const t of ui.nodeTabs ?? []) {
		ctx.addNodeTab({
			id: `${p.id}-${t.id}`,
			label: t.label,
			icon: t.icon ?? 'plug',
			order: t.order ?? 50,
			component: RemoteMount,
			props: { plugin: p, kind: 'nodeTab', id: t.id },
			owner: p.id,
			role: t.role
		});
	}
	for (const w of ui.widgets ?? []) {
		ctx.addDashboardWidget({
			id: `${p.id}:${w.id}`,
			component: RemoteMount,
			size: w.size,
			order: w.order ?? 60,
			props: { plugin: p, kind: 'widget', id: w.id },
			owner: p.id,
			role: w.role
		});
	}
}

export const runtimePlugins = new RuntimePlugins();
