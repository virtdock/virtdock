<script lang="ts">
	import { registry } from '#lib/plugins/registry.svelte.ts';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';
	import RangePicker from '#lib/components/RangePicker.svelte';
</script>

<svelte:head><title>Dashboard · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle">Overview</div>
		<h1>Dashboard</h1>
	</div>
	<div class="actions">
		{#if live.nodes.length > 0}<RangePicker />{/if}
		{#if session.can('admin')}<a class="btn primary" href="/nodes?add=1">+ Add node</a>{/if}
	</div>
</div>

{#if live.connected && live.nodes.length === 0}
	<div class="card empty-state">
		<h2>No nodes yet</h2>
		<p class="muted">Add a libvirt host reachable over SSH (e.g. <code>ssh://user@host</code> or an alias from your <code>~/.ssh/config</code>), or <code>local</code> when virtdock runs on the host itself.</p>
		{#if session.can('admin')}<a class="btn primary" href="/nodes?add=1">Add your first node</a>{:else}<p class="muted">Ask an admin to add one.</p>{/if}
	</div>
{:else}
	<div class="grid">
		{#each registry.widgets.filter((x) => !x.role || session.can(x.role)) as w (w.id)}
			<section class={w.size ?? ''}>
				<w.component {...w.props ?? {}} />
			</section>
		{/each}
	</div>
{/if}

<style>
	.actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.75rem;
	}
	.empty-state {
		padding: 3rem 1.5rem;
		text-align: center;
		display: grid;
		gap: 0.75rem;
		justify-items: center;
	}
	.empty-state p {
		max-width: 36rem;
		margin: 0;
	}
</style>
