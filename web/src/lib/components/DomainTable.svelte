<script lang="ts" module>
	import type { Domain, NodeSummary } from '../api';
	export interface DomainRow {
		node: NodeSummary;
		dom: Domain;
	}
</script>

<script lang="ts">
	import { api } from '../api';
	import { bytes, pct } from '../format';
	import { session } from '../stores/session.svelte';
	import { attempt } from '../stores/toast.svelte';
	import type { TableFilter } from '../table';
	import { isRunning } from '../vm/util';
	import DataTable, { type Column } from './DataTable.svelte';
	import Dialog from './Dialog.svelte';
	import Icon from './Icon.svelte';
	import MigrateDialog from './MigrateDialog.svelte';
	import StatusBadge from './StatusBadge.svelte';

	let {
		rows,
		showNode = false,
		onChange = () => {}
	}: { rows: DomainRow[]; showNode?: boolean; onChange?: () => void } = $props();

	const stateRank: Record<string, number> = { running: 0, paused: 1, shutdown: 2, shutoff: 3 };
	const columns: Column<DomainRow>[] = $derived([
		{ key: 'name', label: 'Name', primary: true, sort: (r) => r.dom.name.toLowerCase() },
		...(showNode ? [{ key: 'node', label: 'Node', sort: (r: DomainRow) => r.node.name }] : []),
		{ key: 'state', label: 'State', sort: (r) => stateRank[r.dom.state] ?? 9 },
		{ key: 'cpu', label: 'CPU', align: 'right', sort: (r) => r.dom.cpuPercent },
		{ key: 'vcpus', label: 'vCPUs', align: 'right', sort: (r) => r.dom.vcpus },
		{ key: 'mem', label: 'Memory', align: 'right', sort: (r) => r.dom.memoryBytes },
		{ key: 'actions', label: 'Actions', actions: true }
	]);

	const stateText: Record<string, string> = { shutoff: 'Shut off', shutdown: 'Shutting down', pmsuspended: 'Suspended' };
	const GiB = 1024 ** 3;
	const cpuAtLeast = (n: number) => (r: DomainRow) => r.dom.state === 'running' && r.dom.cpuPercent >= n;
	const filters: TableFilter<DomainRow>[] = $derived([
		...(showNode ? [{ key: 'node', label: 'Node', value: (r: DomainRow) => r.node.id, text: (r: DomainRow) => r.node.name }] : []),
		{ key: 'state', label: 'State', value: (r) => r.dom.state, text: ({ dom: { state: s } }) => stateText[s] ?? s.charAt(0).toUpperCase() + s.slice(1) },
		{
			key: 'cpu',
			label: 'CPU',
			options: [
				{ value: 'idle', label: 'Under 10%', test: (r) => r.dom.state === 'running' && r.dom.cpuPercent < 10 },
				{ value: '10', label: '10% or more', test: cpuAtLeast(10) },
				{ value: '50', label: '50% or more', test: cpuAtLeast(50) },
				{ value: '80', label: '80% or more', test: cpuAtLeast(80) }
			]
		},
		{ key: 'vcpus', label: 'vCPUs', value: (r) => String(r.dom.vcpus) },
		{
			key: 'mem',
			label: 'Memory',
			options: [
				{ value: 'lt2', label: 'Under 2 GiB', test: (r) => r.dom.memoryBytes < 2 * GiB },
				{ value: '2-8', label: '2 to 8 GiB', test: (r) => r.dom.memoryBytes >= 2 * GiB && r.dom.memoryBytes <= 8 * GiB },
				{ value: 'gt8', label: 'Over 8 GiB', test: (r) => r.dom.memoryBytes > 8 * GiB }
			]
		},
		{
			key: 'flags',
			label: 'Options',
			options: [
				{ value: 'autostart', label: 'Autostart on', test: (r) => r.dom.autostart },
				{ value: 'manual', label: 'Autostart off', test: (r) => !r.dom.autostart },
				{ value: 'restart', label: 'Restart needed', test: (r) => !!r.dom.pendingRestart },
				{ value: 'transient', label: 'Transient', test: (r) => !r.dom.persistent }
			]
		}
	]);

	const vmHref = (r: DomainRow) => `/nodes/${encodeURIComponent(r.node.id)}/vms/${encodeURIComponent(r.dom.name)}`;

	interface Action {
		id: string;
		label: string;
		icon: string;
		danger?: boolean;
		confirm?: string;
	}
	const actionsFor = (d: Domain): Action[] => {
		switch (d.state) {
			case 'shutoff':
			case 'crashed':
				return [
					{ id: 'start', label: 'Start', icon: 'play' },
					{ id: 'migrate', label: 'Migrate', icon: 'migrate' }
				];
			case 'running':
				return [
					{ id: 'shutdown', label: 'Shut down', icon: 'power' },
					{ id: 'reboot', label: 'Reboot', icon: 'reboot' },
					{ id: 'suspend', label: 'Pause', icon: 'pause' },
					{ id: 'migrate', label: 'Migrate', icon: 'migrate' },
					{ id: 'forceoff', label: 'Force off', icon: 'forceoff', danger: true, confirm: 'This is like pulling the power cord. Unsaved data in the VM may be lost.' }
				];
			case 'paused':
			case 'pmsuspended':
				return [
					{ id: 'resume', label: 'Resume', icon: 'play' },
					{ id: 'forceoff', label: 'Force off', icon: 'forceoff', danger: true, confirm: 'This is like pulling the power cord.' }
				];
			default:
				return [{ id: 'forceoff', label: 'Force off', icon: 'forceoff', danger: true, confirm: 'Force the VM off?' }];
		}
	};

	let busy = $state<Record<string, boolean>>({});
	let confirmOpen = $state(false);
	let pending = $state<{ row: DomainRow; action: Action } | null>(null);

	async function run(row: DomainRow, action: Action) {
		if (action.id === 'migrate') return openMigrate(row);
		if (action.confirm && !confirmOpen) {
			pending = { row, action };
			confirmOpen = true;
			return;
		}
		confirmOpen = false;
		const k = `${row.node.id}/${row.dom.name}`;
		busy[k] = true;
		await attempt(() => api.domainAction(row.node.id, row.dom.name, action.id), `${action.label}: ${row.dom.name}`);
		busy[k] = false;
		onChange();
	}

	// ---- migration ----
	let migOpen = $state(false);
	let migRow = $state<DomainRow | null>(null);
	function openMigrate(row: DomainRow) {
		migRow = row;
		migOpen = true;
	}
</script>

<DataTable {rows} {columns} {filters} persist={showNode ? 'vms' : 'node-vms'} key={(r) => `${r.node.id}/${r.dom.uuid}`} search={(r) => `${r.dom.name} ${r.node.name} ${r.dom.state}`} caption="Virtual machines" empty="No virtual machines.">
	{#snippet cell(r, c)}
		{#if c.key === 'name'}
			<a class="vm-name" href={vmHref(r)}>{r.dom.name}</a>
			{#if r.dom.autostart}<span class="badge" title="Starts with the host">autostart</span>{/if}
			{#if !r.dom.persistent}<span class="badge" title="Disappears when shut off">transient</span>{/if}
			{#if r.dom.pendingRestart}<span class="badge warn" title="Saved settings differ from the running VM. They take effect after the VM is shut down and started again.">restart needed</span>{/if}
		{:else if c.key === 'node'}
			<a class="node" href="/nodes/{r.node.id}">{r.node.name}</a>
		{:else if c.key === 'state'}
			<StatusBadge status={r.dom.state} />
		{:else if c.key === 'cpu'}
			<span class="num">{r.dom.state === 'running' ? pct(r.dom.cpuPercent) : '–'}</span>
		{:else if c.key === 'vcpus'}
			<span class="num">{r.dom.vcpus}</span>
		{:else if c.key === 'mem'}
			<span class="num">{bytes(r.dom.memoryBytes, 0)}</span>
		{:else if c.key === 'actions'}
			<div class="acts">
				{#if session.can('operator') && isRunning(r.dom.state)}
					<a class="btn sm" href="{vmHref(r)}?tab=console" title="Console" aria-label="Console: {r.dom.name}">
						<Icon name="monitor" size={15} />
						<span class="act-label">Console</span>
					</a>
				{/if}
				{#each session.can('operator') ? actionsFor(r.dom) : [] as a (a.id)}
					<button
						class="btn sm"
						class:danger={a.danger}
						title={a.label}
						disabled={busy[`${r.node.id}/${r.dom.name}`] || (a.id === 'migrate' && r.node.status !== 'online')}
						onclick={() => run(r, a)}
					>
						<Icon name={a.icon} size={15} />
						<span class="act-label">{a.label}</span>
					</button>
				{/each}
			</div>
		{/if}
	{/snippet}
</DataTable>

<Dialog bind:open={confirmOpen} title="{pending?.action.label} {pending?.row.dom.name}?">
	<p style="margin:0">{pending?.action.confirm}</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (confirmOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={() => pending && run(pending.row, pending.action)}>{pending?.action.label}</button>
	{/snippet}
</Dialog>

{#if migRow}
	<MigrateDialog bind:open={migOpen} node={migRow.node} name={migRow.dom.name} domState={migRow.dom.state} />
{/if}

<style>
	.vm-name {
		font-weight: 600;
		margin-right: 0.35rem;
	}
	.num {
		font-variant-numeric: tabular-nums;
	}
	.node {
		white-space: nowrap;
	}
	.acts {
		display: inline-flex;
		min-width: 6.5rem; /* at least three buttons per line */
		flex-wrap: wrap;
		gap: 0.3rem;
		justify-content: flex-end;
	}
	/* Icon-only buttons in the wide table; labels in the stacked layout. */
	.act-label {
		display: none;
	}
	.acts .btn {
		width: 1.875rem;
		padding: 0;
	}
	@media (pointer: coarse) {
		.acts .btn {
			width: 2.5rem;
		}
	}
	@container (max-width: 640px) {
		.acts {
			justify-content: flex-start;
		}
		.acts .btn {
			width: auto;
			padding: 0.2rem 0.6rem;
		}
		.act-label {
			display: inline;
		}
	}

</style>
