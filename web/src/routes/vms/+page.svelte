<script lang="ts">
	import { goto } from '$app/navigation';
	import { api } from '#lib/api.ts';
	import DomainTable, { type DomainRow } from '#lib/components/DomainTable.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';

	const online = $derived(live.nodes.filter((n) => n.status === 'online'));
	let pick = $state('');

	// All VMs across all online nodes.
	let rows = $state<DomainRow[]>([]);
	let loaded = $state(false);

	async function load() {
		const online = live.nodes.filter((n) => n.status === 'online');
		const results = await Promise.allSettled(online.map(async (node) => (await api.domains(node.id)).map((dom) => ({ node, dom }))));
		rows = results.flatMap((r) => (r.status === 'fulfilled' ? r.value : []));
		loaded = true;
	}

	// Re-fetch whenever any node reports new data.
	const tick = $derived(live.nodes.map((n) => `${n.id}:${n.latest?.t ?? 0}:${n.status}`).join());
	$effect(() => {
		void tick;
		load();
	});
</script>

<svelte:head><title>Virtual machines · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle">All nodes</div>
		<h1>Virtual machines</h1>
	</div>
	{#if !session.can('operator')}
		<!-- viewers cannot create VMs -->
	{:else if online.length === 1}
		<a class="btn primary" href="/nodes/{encodeURIComponent(online[0].id)}/create"><Icon name="plus" size={16} /> Create VM</a>
	{:else if online.length > 1}
		<form class="row" onsubmit={(e) => { e.preventDefault(); if (pick) goto(`/nodes/${encodeURIComponent(pick)}/create`); }}>
			<select class="input" bind:value={pick} aria-label="Node for the new VM">
				<option value="">Create on node…</option>
				{#each online as n (n.id)}<option value={n.id}>{n.name} — {n.domains.running} running</option>{/each}
			</select>
			<button class="btn primary" disabled={!pick}><Icon name="plus" size={16} /> Create VM</button>
		</form>
	{/if}
</div>

<div class="card">
	{#if loaded}
		<DomainTable {rows} showNode onChange={load} />
	{:else}
		<div class="empty">Loading…</div>
	{/if}
</div>
