<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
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
