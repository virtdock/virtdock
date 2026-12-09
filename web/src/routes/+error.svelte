<script lang="ts">
	import { page } from '$app/state';
	import { session } from '#lib/stores/session.svelte.ts';

	const admin = $derived(session.can('admin'));
</script>

<svelte:head><title>Error {page.status} · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle">Error {page.status}</div>
		<h1>{page.status === 404 ? 'Page not found' : 'Something went wrong'}</h1>
	</div>
</div>

<div class="card">
	<div class="card-body">
		<p>{page.error?.message ?? 'Internal Error'}</p>
		{#if admin && page.error?.detail}
			<details open>
				<summary>Technical details (visible to admins only)</summary>
				<pre class="mono">{page.error.detail}</pre>
			</details>
		{/if}
		<div class="actions">
			<button class="btn" onclick={() => history.back()}>Go back</button>
			<button class="btn" onclick={() => location.reload()}>Reload</button>
			<a class="btn primary" href="/">Dashboard</a>
		</div>
	</div>
</div>

<style>
	details {
		margin-top: 1rem;
	}
	summary {
		cursor: pointer;
		color: var(--text-muted);
	}
	pre {
		margin-top: 0.5rem;
		padding: 0.75rem;
		max-height: 24rem;
		overflow: auto;
		white-space: pre-wrap;
		word-break: break-word;
		font-size: 0.8rem;
		background: var(--bg-subtle, rgba(127, 127, 127, 0.08));
		border-radius: var(--radius-sm);
	}
	.actions {
		display: flex;
		gap: 0.5rem;
		margin-top: 1rem;
	}
</style>
