<script lang="ts">
	import { page } from '$app/state';
	import { registry } from '#lib/plugins/registry.svelte.ts';
	import { runtimePlugins } from '#lib/plugins/runtime.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';

	// Host for pages contributed by plugins (ctx.addPage).
	const p = $derived(registry.pages.find((x) => x.path === page.params.path));
</script>

<svelte:head><title>{p?.title ?? 'Plugin'} · virtdock</title></svelte:head>

{#if p && p.role && !session.can(p.role)}
	<div class="card empty">This page needs the {p.role} role.</div>
{:else if p}
	{#key p}
		<p.component {...p.props ?? {}} />
	{/key}
{:else if runtimePlugins.list.length === 0 && !registry.pages.length}
	<div class="card empty" aria-busy="true">Loading…</div>
{:else}
	<div class="card empty">No plugin page at <code>/plugins/{page.params.path}</code>. Is the plugin installed and enabled?</div>
{/if}
