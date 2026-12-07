<script lang="ts">
	import type { NodeSummary } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Meter from '../components/Meter.svelte';
	import StatusBadge from '../components/StatusBadge.svelte';
	import { duration } from '../format';
	import { live } from '../stores/live.svelte';

	const statusRank = { online: 0, connecting: 1, error: 2 };
	const columns: Column<NodeSummary>[] = [
		{ key: 'name', label: 'Node', primary: true, sort: (n) => n.name.toLowerCase() },
		{ key: 'status', label: 'Status', sort: (n) => statusRank[n.status] },
		{ key: 'cpu', label: 'CPU', sort: (n) => n.latest?.cpu ?? -1 },
		{ key: 'mem', label: 'Memory', sort: (n) => n.latest?.mem ?? -1 },
		{ key: 'vms', label: 'VMs', align: 'right', sort: (n) => n.domains.running },
		{ key: 'uptime', label: 'Uptime', align: 'right', sort: (n) => n.uptime ?? 0 }
	];
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Nodes</h2>
		<span class="spacer"></span>
		<a class="btn sm" href="/nodes">Manage</a>
	</div>
	<DataTable rows={live.nodes} {columns} key={(n) => n.id} caption="Nodes" empty="No nodes configured yet.">
		{#snippet cell(n, c)}
			{#if c.key === 'name'}
				<a href="/nodes/{n.id}" class="name">{n.name}</a>
				<div class="muted host">{n.info?.hostname ?? n.endpoint.host ?? n.uri}</div>
			{:else if c.key === 'status'}
				<StatusBadge status={n.status} />
			{:else if c.key === 'cpu'}
				<Meter value={n.status === 'online' ? n.latest?.cpu : undefined} label="CPU usage of {n.name}" />
			{:else if c.key === 'mem'}
				<Meter value={n.status === 'online' ? n.latest?.mem : undefined} label="Memory usage of {n.name}" />
			{:else if c.key === 'vms'}
				<span class="num">{n.domains.running}<span class="muted">&nbsp;/ {n.domains.total}</span></span>
			{:else if c.key === 'uptime'}
				<span class="num">{duration(n.uptime)}</span>
			{/if}
		{/snippet}
	</DataTable>
</div>

<style>
	.name {
		font-weight: 600;
		color: var(--text);
	}
	.host {
		font-size: 0.75rem;
	}
	.num {
		font-variant-numeric: tabular-nums;
	}
</style>
