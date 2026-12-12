<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, type NodeSettings } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import StatusBadge from '#lib/components/StatusBadge.svelte';
	import Tabs from '#lib/components/Tabs.svelte';
	import { ago } from '#lib/format.ts';
	import { registry } from '#lib/plugins/registry.svelte.ts';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';
	import { attempt, toasts } from '#lib/stores/toast.svelte.ts';

	const id = $derived(page.params.id ?? '');
	const node = $derived(live.byId(id));
	const tabs = $derived(node ? registry.nodeTabs.filter((t) => (!t.when || t.when(node)) && (!t.role || session.can(t.role))) : []);
	const active = $derived(tabs.find((t) => t.id === page.url.searchParams.get('tab')) ?? tabs[0]);

	let power = $state<'reboot' | 'poweroff' | null>(null);
	let powerOpen = $state(false);
	let removeOpen = $state(false);

	async function doPower() {
		if (!power) return;
		powerOpen = false;
		await attempt(() => api.power(id, power!), power === 'reboot' ? 'Reboot requested' : 'Shutdown requested');
	}
	// Edit: name, description and connection. The ID (and so the URL)
	// stays the same.
	let editOpen = $state(false);
	const fromConfig = $derived(node?.source === 'config');
	let edit = $state<NodeSettings & { autostartRetry: boolean }>({ name: '', uri: '', autostartRetry: true });
	let editURI = $state('');
	let editError = $state('');
	let saving = $state(false);
	async function openEdit() {
		editError = '';
		try {
			const c = await api.nodeConfig(id);
			edit = { ...c, autostartRetry: c.autostartRetry !== false };
			editURI = c.uri;
			editOpen = true;
		} catch (e) {
			toasts.push('error', (e as Error).message);
		}
	}
	async function save(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		editError = '';
		try {
			const { autostartRetry, ...rest } = edit;
			await api.updateNode(id, { ...rest, ...(autostartRetry ? {} : { autostartRetry: false }) });
			editOpen = false;
			toasts.push('success', edit.uri !== editURI ? `${edit.name} saved; reconnecting` : `${edit.name} saved`);
		} catch (err) {
			editError = (err as Error).message;
		}
		saving = false;
	}

	async function remove() {
		removeOpen = false;
		try {
			await api.removeNode(id);
			goto('/nodes');
		} catch (e) {
			toasts.push('error', (e as Error).message);
		}
	}
</script>

<svelte:head><title>{node?.name ?? 'Node'} · virtdock</title></svelte:head>

{#if !node}
	{#if live.connected}
		<div class="card empty">Node <code>{id}</code> not found. <a href="/nodes">Back to nodes</a></div>
	{:else}
		<div class="empty">Loading…</div>
	{/if}
{:else}
	<div class="page-header">
		<div class="title">
			<div class="pretitle"><a href="/nodes">Nodes</a> / {node.endpoint.kind}</div>
			<h1>{node.name}</h1>
			<div class="row sub">
				<StatusBadge status={node.status} />
				<span class="muted">since {ago(node.since)}</span>
				{#if node.info}<span class="muted">· {node.info.hostname}</span>{/if}
			</div>
		</div>
		<div class="row actions">
			{#if session.can('operator')}
				<button class="btn" onclick={() => attempt(() => api.reconnect(id), 'Refreshing')} title="Poll now / reconnect" aria-label="Refresh">
					<Icon name="refresh" size={16} /> <span class="hide-sm">Refresh</span>
				</button>
			{/if}
			{#if node.capabilities.exec && session.can('admin')}
				<button class="btn" aria-label="Restart host" onclick={() => { power = 'reboot'; powerOpen = true; }} disabled={node.status !== 'online'}>
					<Icon name="reboot" size={16} /> <span class="hide-sm">Restart</span>
				</button>
				<button class="btn danger" aria-label="Shut down host" onclick={() => { power = 'poweroff'; powerOpen = true; }} disabled={node.status !== 'online'}>
					<Icon name="power" size={16} /> <span class="hide-sm">Shut down</span>
				</button>
			{/if}
			{#if session.can('admin')}
				<button class="btn" aria-label="Edit node" title="Rename, or change how virtdock connects" onclick={openEdit}>
					<Icon name="edit" size={16} /> <span class="hide-sm">Edit</span>
				</button>
			{/if}
			{#if node.source === 'user' && session.can('admin')}
				<button class="btn ghost icon" aria-label="Remove node" title="Remove node" onclick={() => (removeOpen = true)}><Icon name="trash" size={16} /></button>
			{/if}
		</div>
	</div>

	{#if node.status === 'error'}
		<div class="alert" style="margin-bottom:1rem">
			<Icon name="alert" />
			<div>
				<strong>Cannot reach {node.name}.</strong> Retrying automatically.
				<div class="mono" style="margin-top:.25rem">{node.error}</div>
			</div>
		</div>
	{/if}

	<Tabs tabs={tabs} active={active?.id ?? ''} href={(t) => `?tab=${t}`} />

	{#if active}
		{#key active.id}
			<active.component {node} {...active.props ?? {}} />
		{/key}
	{/if}

	<Dialog bind:open={powerOpen} title={power === 'reboot' ? `Restart ${node.name}?` : `Shut down ${node.name}?`}>
		<p style="margin-top:0">
			{#if power === 'reboot'}The host will reboot. Running VMs are shut down or suspended according to the
				<code>libvirt-guests</code> settings on the host.{:else}The host will power off and must be started again physically or via IPMI/Wake-on-LAN.{/if}
		</p>
		<p class="muted" style="margin-bottom:0">{node.domains.running} VMs are currently running on this node. Consider migrating them first.</p>
		{#snippet footer()}
			<button class="btn" onclick={() => (powerOpen = false)}>Cancel</button>
			<button class="btn danger solid" onclick={doPower}>{power === 'reboot' ? 'Restart' : 'Shut down'}</button>
		{/snippet}
	</Dialog>

	<Dialog bind:open={editOpen} title="Edit {node.name}">
		<form id="edit-node" onsubmit={save}>
			{#if fromConfig}
				<div class="alert info">
					<Icon name="info" />
					<div>
						{node.name} is defined in virtdock's config file (with Helm: <code>config.nodes</code> in your values), so it's changed
						there. To manage it here instead, remove it from the config, restart virtdock, and add it again under
						<strong>Nodes → Add node</strong> with the name <code>{id}</code> first, so its address, placement rules and
						history stay; then rename it here.
					</div>
				</div>
			{/if}
			<fieldset disabled={fromConfig}>
			<label class="field">
				<span>Name</span>
				<input class="input" required bind:value={edit.name} />
				<small>The address of this page (<code>/nodes/{id}</code>) stays the same.</small>
			</label>
			<label class="field">
				<span>Description <small>(optional)</small></span>
				<input class="input" bind:value={edit.description} />
			</label>
			<label class="field">
				<span>Connection URI</span>
				<input class="input mono" required bind:value={edit.uri} autocapitalize="off" autocomplete="off" spellcheck="false" />
				{#if edit.uri !== editURI}<small>Saving reconnects to the node; its VMs keep running.</small>{/if}
			</label>
			<details>
				<summary class="muted">Advanced</summary>
				<label class="field" style="margin-top:.75rem">
					<span>SSH identity file</span>
					<input class="input mono" bind:value={edit.identityFile} placeholder="~/.ssh/id_ed25519" />
					<small>ssh-agent, default keys and virtdock's own key are tried automatically.</small>
				</label>
				<label class="field">
					<span>Migration URI</span>
					<input class="input mono" bind:value={edit.migrationURI} placeholder="qemu+ssh://host/system" />
					<small>How other libvirt hosts reach this node when migrating VMs to it.</small>
				</label>
				<label class="check">
					<input type="checkbox" bind:checked={edit.autostartRetry} />
					<span>Start VMs that didn't start at boot <small class="muted">— when their storage (NFS) wasn't mounted yet</small></span>
				</label>
			</details>
			</fieldset>
			{#if editError}<div class="alert">{editError}</div>{/if}
		</form>
		{#snippet footer()}
			<button class="btn" onclick={() => (editOpen = false)}>{fromConfig ? 'Close' : 'Cancel'}</button>
			{#if !fromConfig}<button class="btn primary" form="edit-node" type="submit" disabled={saving}>Save</button>{/if}
		{/snippet}
	</Dialog>

	<Dialog bind:open={removeOpen} title="Remove {node.name}?">
		<p style="margin:0">virtdock will stop managing this node. Nothing on the host is changed.</p>
		{#snippet footer()}
			<button class="btn" onclick={() => (removeOpen = false)}>Cancel</button>
			<button class="btn danger solid" onclick={remove}>Remove</button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.title {
		min-width: 0;
	}
	details {
		margin-bottom: 0.9rem;
	}
	fieldset {
		border: 0;
		margin: 0;
		padding: 0;
		min-width: 0;
	}
	.alert.info {
		margin-bottom: 1rem;
	}
	summary {
		cursor: pointer;
	}
	.sub {
		margin-top: 0.4rem;
		font-size: 0.8125rem;
	}
	@media (max-width: 640px) {
		.hide-sm {
			display: none;
		}
		.actions {
			width: 100%;
		}
	}
</style>
