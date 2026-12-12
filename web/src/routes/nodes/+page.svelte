<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, type NodeSummary } from '#lib/api.ts';
	import DataTable, { type Column } from '#lib/components/DataTable.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import StatusBadge from '#lib/components/StatusBadge.svelte';
	import { bytes, pct } from '#lib/format.ts';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';

	let addOpen = $state(page.url.searchParams.has('add') && session.can('admin'));
	let form = $state({ name: '', uri: '', description: '', identityFile: '', migrationURI: '', autostartRetry: true });
	let saving = $state(false);
	let error = $state('');

	$effect(() => {
		if (!addOpen && page.url.searchParams.has('add')) goto('/nodes', { replace: true });
	});

	async function add(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		error = '';
		try {
			const { autostartRetry, ...rest } = form;
			const n = await api.addNode({ ...rest, name: form.name || form.uri, ...(autostartRetry ? {} : { autostartRetry: false }) });
			addOpen = false;
			form = { name: '', uri: '', description: '', identityFile: '', migrationURI: '', autostartRetry: true };
			goto(`/nodes/${n.id}`);
		} catch (err) {
			error = (err as Error).message;
		}
		saving = false;
	}

	const columns: Column<NodeSummary>[] = [
		{ key: 'name', label: 'Node', primary: true, sort: (n) => n.name.toLowerCase() },
		{ key: 'status', label: 'Status', sort: (n) => n.status },
		{ key: 'uri', label: 'Connection' },
		{ key: 'hw', label: 'Hardware', sort: (n) => n.info?.cpus ?? 0 },
		{ key: 'load', label: 'CPU / Mem', sort: (n) => n.latest?.cpu ?? -1 },
		{ key: 'actions', label: 'Actions', actions: true }
	];
</script>

<svelte:head><title>Nodes · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle">Infrastructure</div>
		<h1>Nodes</h1>
	</div>
	{#if session.can('admin')}<button class="btn primary" onclick={() => (addOpen = true)}><Icon name="plus" size={16} /> Add node</button>{/if}
</div>

<div class="card">
	<DataTable rows={live.nodes} {columns} key={(n) => n.id} search={(n) => `${n.name} ${n.uri} ${n.info?.hostname ?? ''}`} caption="Nodes" empty="No nodes yet — add one to get started.">
		{#snippet cell(n, c)}
			{#if c.key === 'name'}
				<a href="/nodes/{n.id}" class="strong">{n.name}</a>
				{#if n.source === 'config'}<span class="badge" title="Defined in the config file">config</span>{/if}
				{#if n.description}<div class="muted small">{n.description}</div>{/if}
			{:else if c.key === 'status'}
				<StatusBadge status={n.status} />
				{#if n.error}<div class="err small" title={n.error}>{n.error}</div>{/if}
			{:else if c.key === 'uri'}
				<span class="mono small">{n.uri}</span>
			{:else if c.key === 'hw'}
				{n.info ? `${n.info.cpus} CPU · ${bytes(n.info.memoryBytes, 0)}` : '–'}
			{:else if c.key === 'load'}
				{n.latest ? `${pct(n.latest.cpu, 0)} / ${pct(n.latest.mem, 0)}` : '–'}
			{:else if c.key === 'actions'}
				<a class="btn sm" href="/nodes/{n.id}">Open <Icon name="chevron-right" size={14} /></a>
			{/if}
		{/snippet}
	</DataTable>
</div>

<Dialog bind:open={addOpen} title="Add node">
	<form id="add-node" onsubmit={add}>
		<label class="field">
			<span>Connection URI</span>
			<input class="input" required bind:value={form.uri} placeholder="ssh://user@host, my-ssh-alias, local" autocapitalize="off" autocomplete="off" spellcheck="false" />
			<small>
				<code>ssh://user@host[:port]</code> or an alias from <code>~/.ssh/config</code> ·
				<code>qemu+ssh://host/system</code> · <code>local</code> · <code>tcp://host:16509</code> · <code>mock://demo</code>
			</small>
		</label>
		<label class="field">
			<span>Name</span>
			<input class="input" bind:value={form.name} placeholder="Defaults to the URI" />
		</label>
		<label class="field">
			<span>Description <small>(optional)</small></span>
			<input class="input" bind:value={form.description} />
		</label>
		<details>
			<summary class="muted">Advanced</summary>
			<label class="field" style="margin-top:.75rem">
				<span>SSH identity file</span>
				<input class="input" bind:value={form.identityFile} placeholder="~/.ssh/id_ed25519" />
				<small>ssh-agent and default keys are tried automatically.</small>
			</label>
			<label class="field">
				<span>Migration URI</span>
				<input class="input" bind:value={form.migrationURI} placeholder="qemu+ssh://host/system" />
				<small>How other libvirt hosts reach this node when migrating VMs to it.</small>
			</label>
			<label class="check">
				<input type="checkbox" bind:checked={form.autostartRetry} />
				<span
					>Start VMs that didn't start at boot <small class="muted"
						>— when their storage (NFS) wasn't mounted yet, virtdock starts them once it is</small
					></span
				>
			</label>
		</details>
		{#if error}<div class="alert">{error}</div>{/if}
	</form>
	{#snippet footer()}
		<button class="btn" onclick={() => (addOpen = false)}>Cancel</button>
		<button class="btn primary" form="add-node" type="submit" disabled={saving}>Add node</button>
	{/snippet}
</Dialog>

<style>
	.strong {
		font-weight: 600;
		color: var(--text);
		margin-right: 0.35rem;
	}
	.small {
		font-size: 0.75rem;
	}
	.err {
		color: var(--critical-text);
		max-width: 22rem;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		margin-top: 0.2rem;
	}
	details {
		margin-bottom: 0.9rem;
	}
	summary {
		cursor: pointer;
	}
</style>
