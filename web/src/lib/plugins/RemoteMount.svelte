<script lang="ts">
	import { untrack } from 'svelte';
	import type { NodeSummary, PluginManifest } from '../api';
	import Icon from '../components/Icon.svelte';
	import { loadModule, makeHost } from './host.svelte';

	// Mounts a runtime plugin's UI (a page, node tab or dashboard widget)
	// into this element. The plugin brings its own framework; it gets the
	// host API and inherits virtdock's CSS (classes and variables).
	let {
		plugin,
		kind,
		id,
		node
	}: { plugin: PluginManifest; kind: 'page' | 'nodeTab' | 'widget'; id: string; node?: NodeSummary } = $props();

	let el = $state<HTMLDivElement>();
	let error = $state('');
	let loading = $state(true);
	let handle: { update?(p: { node?: NodeSummary }): void; destroy?(): void } | void;

	$effect(() => {
		const target = el;
		if (!target) return;
		const p = plugin;
		let gone = false;
		error = '';
		loading = true;
		loadModule(p)
			.then((mod) => {
				if (gone) return;
				handle = mod.mount(target, { kind, id, props: { node: untrack(() => node) }, host: makeHost(p) });
				loading = false;
			})
			.catch((e: unknown) => {
				if (gone) return;
				loading = false;
				error = e instanceof Error ? e.message : String(e);
			});
		return () => {
			gone = true;
			try {
				handle?.destroy?.();
			} catch (e) {
				console.error(`plugin ${p.id}:`, e);
			}
			handle = undefined;
			target.replaceChildren();
		};
	});

	// Pass node updates on without remounting.
	$effect(() => {
		const n = node;
		if (handle && n) untrack(() => handle?.update?.({ node: n }));
	});
</script>

{#if error}
	<div class="card plugin-error" role="alert">
		<div class="card-body">
			<Icon name="alert" />
			<div>
				<strong>{plugin.name} couldn't be loaded.</strong>
				<p class="muted">{error}</p>
				{#if plugin.state && plugin.state !== 'running' && plugin.state !== 'ready'}
					<p class="muted">Its backend is {plugin.state}. An admin can check it under Settings → Plugins.</p>
				{/if}
			</div>
		</div>
	</div>
{:else if loading}
	<div class="plugin-loading muted" aria-busy="true"><Icon name="loader" /> Loading {plugin.name}…</div>
{/if}
<div bind:this={el} class="plugin-root" data-plugin={plugin.id} hidden={!!error}></div>

<style>
	.plugin-error .card-body {
		display: flex;
		gap: 0.75rem;
		align-items: flex-start;
		color: var(--danger, #e5484d);
	}
	.plugin-error p {
		margin: 0.25rem 0 0;
	}
	.plugin-loading {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		padding: 1rem;
	}
	.plugin-root {
		display: contents;
	}
</style>
