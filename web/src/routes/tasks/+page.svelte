<script lang="ts">
	import JobCard from '#lib/components/JobCard.svelte';
	import { live } from '#lib/stores/live.svelte.ts';

	// Long-running work: migrations, image downloads and other jobs, with
	// live progress for what runs now and the history of what finished.
	type Filter = 'all' | 'migrate' | 'download' | 'failed';
	let filter = $state<Filter>('all');
	let q = $state('');

	const sorted = $derived([...live.jobs].sort((a, b) => new Date(b.started).getTime() - new Date(a.started).getTime()));
	const running = $derived(sorted.filter((j) => j.status === 'running'));
	const history = $derived(
		sorted.filter((j) => {
			if (j.status === 'running') return false;
			if (filter === 'failed' && j.status !== 'failed') return false;
			if ((filter === 'migrate' || filter === 'download') && j.kind !== filter) return false;
			const s = q.trim().toLowerCase();
			return !s || [j.title, j.domain, j.user, j.error].some((v) => v?.toLowerCase().includes(s));
		})
	);
</script>

<svelte:head><title>Tasks · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle">Migrations, downloads and other long tasks</div>
		<h1>Tasks</h1>
	</div>
</div>

<section class="card">
	<div class="card-header"><span class="card-title">Running now</span></div>
	<div class="card-body">
		{#if running.length}
			<div class="list">
				{#each running as job (job.id)}<JobCard {job} />{/each}
			</div>
		{:else}
			<div class="empty">Nothing is running.</div>
		{/if}
	</div>
</section>

<section class="card">
	<div class="card-header bar">
		<span class="card-title">History</span>
		<span class="spacer"></span>
		<div class="seg" role="group" aria-label="Show">
			{#each [['all', 'All'], ['migrate', 'Migrations'], ['download', 'Downloads'], ['failed', 'Failed']] as [v, label] (v)}
				<button class="btn sm" class:primary={filter === v} aria-pressed={filter === v} onclick={() => (filter = v as Filter)}>{label}</button>
			{/each}
		</div>
		<input class="input search" type="search" placeholder="Search VM, user, error…" aria-label="Search tasks" bind:value={q} />
	</div>
	<div class="card-body">
		{#if history.length}
			<div class="list">
				{#each history as job (job.id)}<JobCard {job} />{/each}
			</div>
		{:else}
			<div class="empty">{live.jobs.some((j) => j.status !== 'running') ? 'No finished tasks match.' : 'No finished tasks yet.'}</div>
		{/if}
		<p class="muted note">virtdock keeps the last 200 tasks.</p>
	</div>
</section>

<style>
	section + section {
		margin-top: 1rem;
	}
	.bar {
		flex-wrap: wrap;
	}
	.seg {
		display: flex;
		gap: 0.25rem;
		flex-wrap: wrap;
	}
	.search {
		width: 14rem;
		max-width: 100%;
	}
	.list {
		display: grid;
		gap: 0.6rem;
	}
	.note {
		margin: 0.75rem 0 0;
		font-size: 0.75rem;
	}
</style>
