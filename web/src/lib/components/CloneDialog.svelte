<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { api, hostApi, type ClonePlan, type CloneRequest, type NodeSummary, type Pool } from '../api';
	import { bytes } from '../format';
	import { attempt, toasts } from '../stores/toast.svelte';
	import Dialog from './Dialog.svelte';
	import Icon from './Icon.svelte';

	let { open = $bindable(false), node, name }: { open?: boolean; node: NodeSummary; name: string } = $props();

	let newName = $state('');
	let title = $state('');
	let keepHostdevs = $state(false);
	let start = $state(false);
	// Per disk (target device): what the user changed. The rest comes from
	// the server's plan, which follows the name.
	let edited = $state<Record<string, { name?: string; pool?: string }>>({});
	let pools = $state<Pool[]>([]);
	let plan = $state<ClonePlan | null>(null);
	let planErr = $state('');
	let planBusy = $state(false);
	let busy = $state(false);
	let titleSet = false;
	let seq = 0;

	const nameOk = $derived(/^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$/.test(newName));

	$effect(() => {
		if (!open) return;
		untrack(() => {
			newName = `${name}-clone`;
			title = '';
			titleSet = false;
			keepHostdevs = false;
			start = false;
			edited = {};
			plan = null;
			planErr = '';
			hostApi
				.pools(node.id)
				.then((p) => (pools = p.filter((x) => x.active)))
				.catch(() => (pools = []));
		});
	});

	function body(): CloneRequest {
		return {
			name: newName,
			title,
			disks: Object.entries(edited).map(([target, e]) => ({ target, pool: e.pool ?? '', name: e.name ?? '' })),
			keepHostdevs,
			start
		};
	}

	// Ask the server what the clone would create whenever a choice changes:
	// it suggests volume names for the new VM name and reports clashes.
	$effect(() => {
		if (!open) return;
		const b = body();
		if (!nameOk) {
			plan = null;
			planErr = '';
			return;
		}
		const mine = ++seq;
		const t = setTimeout(() => {
			planBusy = true;
			api.clonePlan(node.id, name, b).then(
				(p) => {
					if (mine !== seq) return;
					plan = p;
					planErr = '';
					planBusy = false;
					if (!titleSet) {
						titleSet = true;
						title = p.title;
					}
				},
				(e: Error) => {
					if (mine !== seq) return;
					planErr = e.message;
					planBusy = false;
				}
			);
		}, 250);
		return () => clearTimeout(t);
	});

	function edit(target: string, field: 'name' | 'pool', value: string) {
		edited = { ...edited, [target]: { ...edited[target], [field]: value } };
	}

	const ready = $derived(nameOk && !!plan && !planErr && !planBusy && !busy);

	async function clone() {
		if (!ready) return;
		busy = true;
		const r = await attempt(() => api.clone(node.id, name, body()));
		busy = false;
		if (!r) return;
		for (const w of r.warnings ?? []) toasts.push('error', w, 12000);
		toasts.push('success', `Cloned ${name} to ${r.name}.`);
		open = false;
		goto(`/nodes/${encodeURIComponent(node.id)}/vms/${encodeURIComponent(r.name)}`);
	}
</script>

<Dialog bind:open title="Clone {name}">
	<p class="muted small intro">
		A new VM with the same settings. Its disks are new and <strong>empty</strong>, with the same size and format; MAC addresses,
		UUID and UEFI variables are new. Snapshots and autostart are not copied.
	</p>

	<label class="field">
		<span>Name</span>
		<!-- svelte-ignore a11y_autofocus -->
		<input class="input mono" bind:value={newName} autocomplete="off" spellcheck="false" autofocus />
		{#if newName && !nameOk}<small class="err">Letters, digits and _ . + - only; up to 64 characters.</small>{/if}
	</label>

	{#if plan?.title}
		<label class="field">
			<span>Title</span>
			<input class="input" bind:value={title} />
		</label>
	{/if}

	<fieldset>
		<legend>Disks</legend>
		{#if !plan && planBusy}
			<p class="muted small">Looking at the disks…</p>
		{:else if plan && plan.disks.length === 0}
			<p class="muted small">This VM has no disks to create.</p>
		{:else if plan}
			<ul class="disks">
				{#each plan.disks as d (d.target)}
					<li>
						<span class="mono">{d.target}</span>
						<small class="muted">{bytes(d.sizeBytes)} {d.format} · from <span class="mono" title={d.source}>{d.source}</span></small>
						<label class="pick">
							<span>Volume</span>
							<input class="input mono" value={edited[d.target]?.name ?? d.name} oninput={(e) => edit(d.target, 'name', e.currentTarget.value)} spellcheck="false" />
						</label>
						<label class="pick">
							<span>Pool</span>
							<select class="input" value={edited[d.target]?.pool ?? d.pool} onchange={(e) => edit(d.target, 'pool', e.currentTarget.value)}>
								{#if !pools.some((p) => p.name === d.pool)}<option value={d.pool}>{d.pool}</option>{/if}
								{#each pools as p (p.name)}
									<option value={p.name}>{p.name} — {p.path} · {bytes(p.available)} free</option>
								{/each}
							</select>
						</label>
					</li>
				{/each}
			</ul>
		{/if}
		{#if planErr}
			<div class="alert" role="alert"><Icon name="circle-x" /><div>{planErr}</div></div>
		{/if}
	</fieldset>

	<fieldset>
		<legend>Options</legend>
		{#if plan && plan.hostdevs > 0}
			<label class="check">
				<input type="checkbox" bind:checked={keepHostdevs} />
				<span>Keep passthrough devices ({plan.hostdevs}) <small class="muted">— only one running VM can use a device at a time</small></span>
			</label>
		{/if}
		<label class="check"><input type="checkbox" bind:checked={start} /> <span>Start after cloning</span></label>
	</fieldset>

	{#snippet footer()}
		<button class="btn" onclick={() => (open = false)}>Cancel</button>
		<button class="btn primary" disabled={!ready} onclick={clone}><Icon name="copy" size={16} /> {busy ? 'Cloning…' : 'Clone'}</button>
	{/snippet}
</Dialog>

<style>
	.intro {
		margin: 0 0 0.75rem;
	}
	fieldset {
		border: 0;
		padding: 0;
		margin: 0.75rem 0 0;
	}
	legend {
		font-size: 0.7rem;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--text-muted);
		margin-bottom: 0.35rem;
	}
	.err {
		color: var(--critical-text);
		font-size: 0.75rem;
	}
	.disks {
		list-style: none;
		padding: 0;
		margin: 0.25rem 0;
		display: grid;
		gap: 0.6rem;
	}
	.disks li {
		display: grid;
		grid-template-columns: auto 1fr;
		column-gap: 0.5rem;
		row-gap: 0.2rem;
		font-size: 0.8rem;
	}
	.disks small,
	.pick {
		grid-column: 2;
	}
	.pick {
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}
	.pick span {
		width: 3.5rem;
		color: var(--text-muted);
	}
	.pick .input {
		flex: 1;
		min-width: 0;
		padding-top: 0.2rem;
		padding-bottom: 0.2rem;
	}
</style>
