<script lang="ts">
	import { page } from '$app/state';
	import { registry } from '#lib/plugins/registry.svelte.ts';

	// Host for pages contributed by plugins (ctx.addPage).
	const p = $derived(registry.pages.find((x) => x.path === page.params.path));
</script>

<svelte:head><title>{p?.title ?? 'Plugin'} · virtdock</title></svelte:head>

{#if p}
	<p.component />
{:else}
	<div class="card empty">No plugin page at <code>/plugins/{page.params.path}</code>.</div>
{/if}
