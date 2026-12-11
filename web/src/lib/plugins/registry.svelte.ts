import type { Component } from 'svelte';
import type { NodeSummary, Role } from '../api';
import { registerScheme, type Scheme } from '../themes';

/**
 * Frontend extension points.
 *
 * virtdock's own dashboard widgets, navigation and node tabs are registered
 * through this registry exactly like a plugin would, so the extension API is
 * exercised by core code. A plugin is a module exporting a `UIPlugin`; list
 * it in `plugins/index.ts`. Backend counterparts live in internal/plugin and
 * are announced via GET /api/plugins.
 *
 * Plugins installed at runtime register through the same registry
 * (runtime.svelte.ts), with `owner` set so they can be removed again.
 */

/** Fields every contribution may carry. */
interface Contribution {
	/** Plugin that added it; set for runtime plugins. */
	owner?: string;
	/** Least role that sees it (everyone signed in when unset). */
	role?: Role;
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	props?: Record<string, any>;
}

export type IconName = string;

export interface NavItem extends Contribution {
	id: string;
	label: string;
	href: string;
	icon: IconName;
	order?: number;
	/** Section heading in the sidebar. */
	section?: string;
	/** A number shown next to the label (e.g. running tasks); 0 or undefined hides it. */
	badge?: () => number | undefined;
}

export interface DashboardWidget extends Contribution {
	id: string;
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	component: Component<any>;
	/** Grid classes, e.g. "lg-6" – see app.css `.grid`. */
	size?: string;
	order?: number;
}

export interface NodeTab extends Contribution {
	id: string;
	label: string;
	icon?: IconName;
	/** Gets `node`, plus `props`. */
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	component: Component<any>;
	order?: number;
	/** Hide the tab for nodes that lack a capability. */
	when?: (node: NodeSummary) => boolean;
}

export interface PluginPage extends Contribution {
	/** Served at /plugins/<path>. */
	path: string;
	title: string;
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	component: Component<any>;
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

	/** Removes everything a plugin added. */
	drop(owner: string) {
		this.nav = this.nav.filter((x) => x.owner !== owner);
		this.widgets = this.widgets.filter((x) => x.owner !== owner);
		this.nodeTabs = this.nodeTabs.filter((x) => x.owner !== owner);
		this.pages = this.pages.filter((x) => x.owner !== owner);
		this.plugins = this.plugins.filter((x) => x.id !== owner);
	}

	/** The functions a plugin's setup() gets. */
	context(): PluginContext {
		return {
			addNavItem: (i) => (this.nav = [...this.nav.filter((x) => x.id !== i.id), i].sort(byOrder)),
			addDashboardWidget: (w) => (this.widgets = [...this.widgets.filter((x) => x.id !== w.id), w].sort(byOrder)),
			addNodeTab: (t) => (this.nodeTabs = [...this.nodeTabs.filter((x) => x.id !== t.id), t].sort(byOrder)),
			addPage: (pg) => (this.pages = [...this.pages.filter((x) => x.path !== pg.path), pg]),
			addScheme: registerScheme
		};
	}

	use(p: UIPlugin) {
		if (this.plugins.some((x) => x.id === p.id)) return;
		this.plugins.push({ id: p.id, name: p.name });
		p.setup(this.context());
	}
}

export const registry = new Registry();
