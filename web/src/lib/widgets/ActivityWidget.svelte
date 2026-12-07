<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type LogEntry } from '../api';
	import Icon from '../components/Icon.svelte';
	import LogList from '../components/LogList.svelte';
	import { live } from '../stores/live.svelte';

	// Merges virtdock's activity log + warnings from every node's journal
	// (fetched) with live activity entries streamed over SSE.
	let fetched = $state<LogEntry[]>([]);
	let loading = $state(false);

	async function load() {
		loading = true;
		try {
			fetched = await api.logs(40);
		} catch {
			/* shown as empty */
		}
		loading = false;
	}

	onMount(() => {
		load();
		const t = setInterval(load, 60000);
		return () => clearInterval(t);
	});

	const entries = $derived.by(() => {
		// Activity entries carry an id; the same entry can arrive both via SSE
		// and in the fetched list, so de-duplicate on it.
		// eslint-disable-next-line svelte/prefer-svelte-reactivity -- local to this derivation
		const seen = new Set<number>();
		return [...live.activity, ...fetched]
			.filter((e) => !e.id || (!seen.has(e.id) && !!seen.add(e.id)))
			.sort((a, b) => new Date(b.time).getTime() - new Date(a.time).getTime())
			.slice(0, 40);
	});
	const nodeName = (id: string) => live.byId(id)?.name ?? id;
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Latest logs</h2>
		<span class="muted" style="font-size:.75rem">activity + journal warnings</span>
		<span class="spacer"></span>
		<button class="btn ghost icon sm" onclick={load} aria-label="Refresh logs" disabled={loading}>
			<Icon name="refresh" size={16} class={loading ? 'spin' : ''} />
		</button>
	</div>
	<div class="scroll">
		<LogList {entries} {nodeName} empty={loading ? 'Loading…' : 'No recent log entries.'} />
	</div>
</div>

<style>
	.scroll {
		max-height: 26rem;
		overflow-y: auto;
	}
</style>
