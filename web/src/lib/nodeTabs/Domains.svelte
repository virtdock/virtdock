<script lang="ts">
	import { api, type Domain, type NodeSummary } from '../api';
	import DomainTable from '../components/DomainTable.svelte';
	import Icon from '../components/Icon.svelte';
	import { session } from '../stores/session.svelte';

	let { node }: { node: NodeSummary } = $props();
	let domains = $state<Domain[]>([]);
	let error = $state('');
	let loaded = $state(false);

	async function load() {
		try {
			domains = await api.domains(node.id);
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
		loaded = true;
	}

	// Refresh whenever the node reports a new sample (every poll interval).
	$effect(() => {
		void node.latest?.t;
		void node.id;
		load();
	});

	const rows = $derived(domains.map((dom) => ({ node, dom })));
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Virtual machines</h2>
		<span class="muted" style="font-size:.75rem">{node.domains.running} running · {node.domains.total} total</span>
		<span class="spacer"></span>
		{#if node.status === 'online' && session.can('operator')}<a class="btn sm primary" href="/nodes/{encodeURIComponent(node.id)}/create"><Icon name="plus" size={14} /> Create VM</a>{/if}
	</div>
	{#if error}<div class="alert" style="margin:1rem">{error}</div>{/if}
	{#if loaded}
		<DomainTable {rows} onChange={load} />
	{:else}
		<div class="empty">Loading…</div>
	{/if}
</div>
