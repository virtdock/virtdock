import type { Component } from 'svelte';
import type { NodeSummary } from '../api';
import { registerScheme, type Scheme } from '../themes';

/**
 * Frontend extension points.
 *
 * virtdock's own dashboard widgets, navigation and node tabs are registered
 * through this registry exactly like a plugin would, so the extension API is
 * exercised by core code. A plugin is a module exporting a `UIPlugin`; list
 * it in `plugins/index.ts`. Backend counterparts live in internal/plugin and
 * are announced via GET /api/plugins.
 */

export type IconName = string;

export interface NavItem {
	id: string;
	label: string;
	href: string;
	icon: IconName;
	order?: number;
	/** Section heading in the sidebar. */
	section?: string;
}

export interface DashboardWidget {
	id: string;
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	component: Component<any>;
	props?: Record<string, unknown>;
	/** Grid classes, e.g. "lg-6" – see app.css `.grid`. */
	size?: string;
	order?: number;
}

export interface NodeTab {
	id: string;
	label: string;
	icon?: IconName;
	component: Component<{ node: NodeSummary }>;
	order?: number;
	/** Hide the tab for nodes that lack a capability. */
	when?: (node: NodeSummary) => boolean;
}

export interface PluginPage {
	/** Served at /plugins/<path>. */
	path: string;
	title: string;
	component: Component;
}

export interface PluginContext {
	addNavItem(item: NavItem): void;
	addDashboardWidget(w: DashboardWidget): void;
	addNodeTab(t: NodeTab): void;
	addPage(p: PluginPage): void;
	addScheme(s: Scheme): void;
}

export interface UIPlugin {
	id: string;
	name: string;
	setup(ctx: PluginContext): void;
}

const byOrder = <T extends { order?: number }>(a: T, b: T) => (a.order ?? 100) - (b.order ?? 100);

class Registry {
	nav = $state<NavItem[]>([]);
	widgets = $state<DashboardWidget[]>([]);
	nodeTabs = $state<NodeTab[]>([]);
	pages = $state<PluginPage[]>([]);
	plugins = $state<{ id: string; name: string }[]>([]);

	use(p: UIPlugin) {
		if (this.plugins.some((x) => x.id === p.id)) return;
		this.plugins.push({ id: p.id, name: p.name });
		p.setup({
			addNavItem: (i) => (this.nav = [...this.nav.filter((x) => x.id !== i.id), i].sort(byOrder)),
			addDashboardWidget: (w) => (this.widgets = [...this.widgets.filter((x) => x.id !== w.id), w].sort(byOrder)),
			addNodeTab: (t) => (this.nodeTabs = [...this.nodeTabs.filter((x) => x.id !== t.id), t].sort(byOrder)),
			addPage: (pg) => (this.pages = [...this.pages.filter((x) => x.path !== pg.path), pg]),
			addScheme: registerScheme
		});
	}
}

export const registry = new Registry();
