import type { UIPlugin } from './registry.svelte';
import SummaryTiles from '../widgets/SummaryTiles.svelte';
import ClusterChart from '../widgets/ClusterChart.svelte';
import NodesWidget from '../widgets/NodesWidget.svelte';
import ActivityWidget from '../widgets/ActivityWidget.svelte';
import Overview from '../nodeTabs/Overview.svelte';
import Domains from '../nodeTabs/Domains.svelte';
import Logs from '../nodeTabs/Logs.svelte';
import TerminalTab from '../nodeTabs/TerminalTab.svelte';
import Networking from '../nodeTabs/Networking.svelte';
import Firewall from '../nodeTabs/Firewall.svelte';
import Storage from '../nodeTabs/Storage.svelte';
import Hardware from '../nodeTabs/Hardware.svelte';
import { session } from '../stores/session.svelte';
import { live } from '../stores/live.svelte';

/** Built-in UI, registered through the same API plugins use. */
export const core: UIPlugin = {
	id: 'core',
	name: 'virtdock core',
	setup(ctx) {
		ctx.addNavItem({ id: 'dashboard', label: 'Dashboard', href: '/', icon: 'dashboard', order: 10 });
		ctx.addNavItem({ id: 'nodes', label: 'Nodes', href: '/nodes', icon: 'server', order: 20 });
		ctx.addNavItem({ id: 'vms', label: 'Virtual machines', href: '/vms', icon: 'vm', order: 30 });
		ctx.addNavItem({ id: 'tasks', label: 'Tasks', href: '/tasks', icon: 'clock', order: 40, badge: () => live.jobs.filter((j) => j.status === 'running').length });
		ctx.addNavItem({ id: 'settings', label: 'Settings', href: '/settings', icon: 'settings', order: 90 });

		ctx.addDashboardWidget({ id: 'summary', component: SummaryTiles, order: 10 });
		ctx.addDashboardWidget({ id: 'cpu', component: ClusterChart, props: { metric: 'cpu' }, size: 'lg-6', order: 20 });
		ctx.addDashboardWidget({ id: 'mem', component: ClusterChart, props: { metric: 'mem' }, size: 'lg-6', order: 30 });
		ctx.addDashboardWidget({ id: 'nodes', component: NodesWidget, size: 'lg-7', order: 40 });
		ctx.addDashboardWidget({ id: 'activity', component: ActivityWidget, size: 'lg-5', order: 50 });

		ctx.addNodeTab({ id: 'overview', label: 'Overview', icon: 'activity', component: Overview, order: 10 });
		ctx.addNodeTab({ id: 'vms', label: 'Virtual machines', icon: 'vm', component: Domains, order: 20 });
		ctx.addNodeTab({ id: 'networking', label: 'Networking', icon: 'network', component: Networking, order: 22 });
		ctx.addNodeTab({ id: 'storage', label: 'Storage', icon: 'database', component: Storage, order: 24 });
		ctx.addNodeTab({ id: 'hardware', label: 'Hardware', icon: 'chip', component: Hardware, order: 25, when: (n) => n.status === 'online' });
		ctx.addNodeTab({ id: 'firewall', label: 'Firewall', icon: 'shield', component: Firewall, order: 26, when: (n) => n.capabilities.exec });
		ctx.addNodeTab({ id: 'logs', label: 'Logs', icon: 'logs', component: Logs, order: 30, when: (n) => n.capabilities.exec && session.can('admin') });
		ctx.addNodeTab({ id: 'terminal', label: 'Terminal', icon: 'terminal', component: TerminalTab, order: 40, when: (n) => n.capabilities.terminal && session.can('admin') });
	}
};
