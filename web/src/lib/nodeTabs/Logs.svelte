<script lang="ts">
	import { api, type LogEntry, type NodeSummary } from '../api';
	import Icon from '../components/Icon.svelte';
	import LogList from '../components/LogList.svelte';

	let { node }: { node: NodeSummary } = $props();

	let entries = $state<LogEntry[]>([]);
	let loading = $state(false);
	let error = $state('');
	let priority = $state(6);
	let unit = $state('');
	let lines = $state(200);

	async function load() {
		loading = true;
		error = '';
		try {
			entries = await api.nodeLogs(node.id, { priority, unit: unit.trim(), lines });
		} catch (e) {
			error = (e as Error).message;
		}
		loading = false;
	}

	$effect(() => {
		void node.id;
		load();
	});
</script>

<div class="card">
	<form class="filters" onsubmit={(e) => { e.preventDefault(); load(); }}>
		<label class="f">
			<span class="label">Severity</span>
			<select class="input" bind:value={priority} onchange={load}>
				<option value={3}>Errors</option>
				<option value={4}>Warnings and up</option>
				<option value={5}>Notice and up</option>
				<option value={6}>Info and up</option>
				<option value={7}>Everything</option>
			</select>
		</label>
		<label class="f">
			<span class="label">Unit</span>
			<input class="input" placeholder="e.g. libvirtd, virtqemud, sshd" bind:value={unit} />
		</label>
		<label class="f small">
			<span class="label">Lines</span>
			<select class="input" bind:value={lines} onchange={load}>
				<option value={100}>100</option>
				<option value={200}>200</option>
				<option value={500}>500</option>
				<option value={1000}>1000</option>
			</select>
		</label>
		<button class="btn" type="submit" disabled={loading}><Icon name="refresh" size={16} class={loading ? 'spin' : ''} /> Refresh</button>
	</form>
	{#if error}<div class="alert" style="margin:1rem">{error}</div>{/if}
	<div class="scroll">
		<LogList {entries} showNode={false} empty={loading ? 'Loading…' : 'No entries match.'} />
	</div>
</div>

<style>
	.filters {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		gap: 0.75rem;
		padding: 0.75rem 1rem;
		border-bottom: 1px solid var(--border);
	}
	.f {
		display: grid;
		gap: 0.25rem;
		flex: 1 1 12rem;
	}
	.f.small {
		flex: 0 1 6rem;
	}
	.scroll {
		max-height: 65dvh;
		overflow-y: auto;
	}
</style>
