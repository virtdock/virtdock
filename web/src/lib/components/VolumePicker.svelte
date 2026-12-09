<script lang="ts">
	import { hostApi, type Pool, type Volume } from '../api';
	import { bytes } from '../format';
	import ImageImport from './ImageImport.svelte';

	// Choose a file from a storage pool, or type a path on the host.
	let {
		nodeId,
		// No fallback: callers bind optional fields (DiskSpec.path), and Svelte
		// throws props_invalid_value on bind:path={undefined} with a fallback.
		path = $bindable(),
		filter,
		label = 'Image'
	}: { nodeId: string; path?: string; filter?: (v: Volume) => boolean; label?: string } = $props();

	let pools = $state<Pool[]>([]);
	let pool = $state('');
	let volumes = $state<Volume[]>([]);
	let custom = $state(false);
	let error = $state('');
	let rev = $state(0); // bumped after an import to reload the volume list

	$effect(() => {
		hostApi
			.pools(nodeId)
			.then((p) => {
				pools = p.filter((x) => x.active);
				// Prefer a pool that has matching files (e.g. an "iso" pool).
				pool = pools.find((x) => /iso|image/i.test(x.name))?.name ?? pools[0]?.name ?? '';
			})
			.catch((e) => (error = e.message));
	});
	$effect(() => {
		if (!pool) return;
		void rev;
		hostApi
			.volumes(nodeId, pool)
			.then((v) => {
				volumes = filter ? v.filter(filter) : v;
				error = '';
			})
			.catch((e) => {
				volumes = [];
				error = e.message;
			});
	});
</script>

<div class="picker">
	<div class="seg" role="radiogroup" aria-label="{label} source">
		<button type="button" role="radio" aria-checked={!custom} class:on={!custom} onclick={() => (custom = false)}>From storage pool</button>
		<button type="button" role="radio" aria-checked={custom} class:on={custom} onclick={() => (custom = true)}>Path on host</button>
	</div>
	{#if custom}
		<label class="field">
			<span>{label} path</span>
			<input class="input mono" bind:value={path} placeholder="/var/lib/libvirt/images/disk.qcow2" />
		</label>
	{:else}
		<div class="form-grid">
			<label class="field">
				<span>Pool</span>
				<select class="input" bind:value={pool}>
					{#each pools as p (p.name)}<option value={p.name}>{p.name} ({p.path})</option>{/each}
				</select>
			</label>
			<label class="field">
				<span>{label}</span>
				<select class="input" bind:value={path}>
					<option value="">— choose —</option>
					{#if path && !volumes.some((v) => v.path === path)}<option value={path}>{path.split('/').pop()}</option>{/if}
					{#each volumes as v (v.path)}
						<option value={v.path}>{v.name} · {bytes(v.capacity, 1)}{v.usedBy.length ? ` · used by ${v.usedBy.join(', ')}` : ''}</option>
					{/each}
				</select>
			</label>
		</div>
		{#if volumes.length === 0 && pool}<p class="hint">No matching files in {pool} yet. Upload one or download it from a URL:</p>{/if}
		<ImageImport
			nodeId={nodeId}
			{pool}
			onimported={(p) => {
				path = p;
				rev++;
			}}
		/>
	{/if}
	{#if error}<p class="hint" style="color:var(--critical)">{error}</p>{/if}
</div>

<style>
	.picker .seg {
		margin-bottom: 0.75rem;
	}
</style>
