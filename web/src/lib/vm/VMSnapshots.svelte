<script lang="ts">
	import { untrack } from 'svelte';
	import { vmApi, type Snapshot } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Dialog from '../components/Dialog.svelte';
	import Icon from '../components/Icon.svelte';
	import StatusBadge from '../components/StatusBadge.svelte';
	import { dateTime } from '../format';
	import { change, isRunning, type VMProps } from './util';
	import { session } from '../stores/session.svelte';
	const operator = $derived(session.can('operator'));

	let { node, vm, reload }: VMProps = $props();

	let snaps = $state<Snapshot[]>([]);
	let loaded = $state(false);
	async function load() {
		snaps = await vmApi.snapshots(node.id, vm.name).catch(() => []);
		loaded = true;
	}
	const count = $derived(vm.snapshots);
	$effect(() => {
		void count;
		untrack(load);
	});
	const after = async () => {
		await load();
		await reload();
	};

	const columns: Column<Snapshot>[] = [
		{ key: 'name', label: 'Name', primary: true, sort: (s) => s.name },
		{ key: 'created', label: 'Created', sort: (s) => s.created },
		{ key: 'state', label: 'VM state' },
		{ key: 'kind', label: 'Type' },
		{ key: 'actions', label: 'Actions', actions: true }
	];

	let createOpen = $state(false);
	let name = $state('');
	let description = $state('');
	let diskOnly = $state(false);
	let busy = $state(false);
	async function create() {
		busy = true;
		const ok = await change(() => vmApi.snapshot(node.id, vm.name, { name, description, diskOnly }), 'Snapshot created', after);
		busy = false;
		if (ok) createOpen = false;
	}

	let pick = $state<{ s: Snapshot; op: 'revert' | 'delete' } | null>(null);
	let pickOpen = $state(false);
	async function confirmPick() {
		if (!pick) return;
		pickOpen = false;
		const { s, op } = pick;
		busy = true;
		if (op === 'revert') await change(() => vmApi.revert(node.id, vm.name, s.name), `Reverted to ${s.name}`, after);
		else await change(() => vmApi.deleteSnapshot(node.id, vm.name, s.name), `Deleted snapshot ${s.name}`, after);
		busy = false;
	}
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Snapshots</h2>
		<span class="spacer"></span>
		{#if operator}<button class="btn sm primary" disabled={busy} onclick={() => { name = ''; description = ''; diskOnly = false; createOpen = true; }}><Icon name="camera" size={14} /> Take snapshot</button>{/if}
	</div>
	{#if loaded}
		<DataTable rows={snaps} {columns} key={(s) => s.name} caption="Snapshots" empty="No snapshots yet.">
			{#snippet cell(s, c)}
				{#if c.key === 'name'}
					<strong>{s.name}</strong>
					{#if s.current}<span class="badge">current</span>{/if}
					{#if s.description}<div class="muted small">{s.description}</div>{/if}
				{:else if c.key === 'created'}
					{dateTime(s.created)}
				{:else if c.key === 'state'}
					<StatusBadge status={s.state} />
				{:else if c.key === 'kind'}
					{s.memory ? 'disks + memory' : 'disks only'} · {s.external ? 'external' : 'internal'}
				{:else if c.key === 'actions'}
					<div class="toolbar">
						{#if operator}<button class="btn sm" disabled={busy} onclick={() => { pick = { s, op: 'revert' }; pickOpen = true; }}><Icon name="undo" size={14} /> Revert</button>
						<button class="btn sm danger" disabled={busy} onclick={() => { pick = { s, op: 'delete' }; pickOpen = true; }}><Icon name="trash" size={14} /> Delete</button>{/if}
					</div>
				{/if}
			{/snippet}
		</DataTable>
	{:else}
		<div class="empty">Loading…</div>
	{/if}
</div>

<Dialog bind:open={createOpen} title="Snapshot {vm.name}">
	<label class="field"><span>Name <small>(optional)</small></span><input class="input" bind:value={name} placeholder="snap-YYYYMMDD-hhmmss" /></label>
	<label class="field"><span>Description</span><textarea class="input" style="min-height:4rem;font-family:inherit" bind:value={description} placeholder="before upgrading to …"></textarea></label>
	{#if isRunning(vm.state)}
		<label class="check"><input type="checkbox" bind:checked={diskOnly} /> <span>Disks only <small class="muted">— skip saving memory (crash-consistent, faster)</small></span></label>
		<p class="hint">A snapshot of a running VM includes its memory, so reverting resumes exactly where it was. The VM pauses briefly while memory is saved.</p>
	{/if}
	{#if vm.firmware === 'efi'}<p class="hint">UEFI VMs with raw firmware variables get external snapshots (overlay files next to each disk).</p>{/if}
	{#snippet footer()}
		<button class="btn" onclick={() => (createOpen = false)}>Cancel</button>
		<button class="btn primary" disabled={busy} onclick={create}>{busy ? 'Saving…' : 'Take snapshot'}</button>
	{/snippet}
</Dialog>

<Dialog bind:open={pickOpen} title="{pick?.op === 'revert' ? 'Revert to' : 'Delete'} {pick?.s.name}?">
	<p style="margin:0">
		{#if pick?.op === 'revert'}
			{vm.name} returns to the state of <strong>{pick.s.name}</strong> ({pick.s.state}). Changes made since then are lost.
		{:else}
			The snapshot is deleted{pick?.s.external ? ' and its overlay is merged back into the disks' : ''}. The VM itself is not changed.
		{/if}
	</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (pickOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={confirmPick}>{pick?.op === 'revert' ? 'Revert' : 'Delete'}</button>
	{/snippet}
</Dialog>

<style>
	.small {
		font-size: 0.75rem;
	}
</style>
