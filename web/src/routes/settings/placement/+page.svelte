<script lang="ts">
	import { api, type PlacementStatus } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';
	import { attempt, succeeded } from '#lib/stores/toast.svelte.ts';

	// Rules that keep VMs on different nodes, so one node going down takes
	// at most one of them.
	let rules = $state<PlacementStatus[]>([]);
	let loaded = $state(false);
	const operator = $derived(session.can('operator'));
	const nodeName = (id?: string) => (id ? (live.byId(id)?.name ?? id) : '');

	async function load() {
		const r = await attempt(() => api.placement());
		if (r) rules = r;
		loaded = true;
	}
	// Reload when rules change, and when VMs move or change state.
	const tick = $derived(live.nodes.map((n) => `${n.id}:${n.status}:${n.domains.running}:${n.domains.total}`).join());
	$effect(() => {
		void live.placementRev;
		void tick;
		load();
	});

	// ---- edit ----
	let open = $state(false);
	let editId = $state('');
	let name = $state('');
	let picked = $state<string[]>([]);
	let strict = $state(false);
	let filter = $state('');
	let saving = $state(false);
	// Every VM on the online nodes, with where it is.
	let vms = $state<{ name: string; node: string; running: boolean }[]>([]);

	async function loadVMs() {
		const online = live.nodes.filter((n) => n.status === 'online');
		const res = await Promise.allSettled(online.map(async (n) => (await api.domains(n.id)).map((d) => ({ name: d.name, node: n.name, running: d.state === 'running' || d.state === 'paused' }))));
		const all = res.flatMap((r) => (r.status === 'fulfilled' ? r.value : []));
		// A VM defined on two nodes shows once, where it runs. A temporary
		// map, not reactive state.
		// eslint-disable-next-line svelte/prefer-svelte-reactivity
		const by = new Map<string, (typeof all)[number]>();
		for (const v of all) if (!by.has(v.name) || v.running) by.set(v.name, v);
		vms = [...by.values()].sort((a, b) => a.name.localeCompare(b.name));
	}
	function edit(r?: PlacementStatus) {
		editId = r?.id ?? '';
		name = r?.name ?? '';
		picked = [...(r?.vms ?? [])];
		strict = r?.strict ?? false;
		filter = '';
		open = true;
		loadVMs();
	}
	// Rule members no online node has (yet) stay in the list.
	const choices = $derived([...vms, ...picked.filter((p) => !vms.some((v) => v.name === p)).map((p) => ({ name: p, node: '', running: false }))]);
	const shown = $derived(choices.filter((v) => !filter.trim() || v.name.toLowerCase().includes(filter.trim().toLowerCase())));
	function toggle(vm: string) {
		picked = picked.includes(vm) ? picked.filter((p) => p !== vm) : [...picked, vm];
	}
	async function save() {
		saving = true;
		const ok = await succeeded(() => api.savePlacement({ id: editId || undefined, name, vms: picked, strict }), `Rule “${name}” saved`);
		saving = false;
		if (ok) {
			open = false;
			load();
		}
	}

	let delRule = $state<PlacementStatus>();
	let delOpen = $state(false);
	async function remove() {
		const r = delRule;
		if (!r) return;
		if (await succeeded(() => api.deletePlacement(r.id), `Rule “${r.name}” deleted`)) {
			delOpen = false;
			load();
		}
	}
</script>

<svelte:head><title>Placement rules · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle"><a href="/settings">Settings</a></div>
		<h1>Placement rules</h1>
	</div>
	{#if operator}<button class="btn primary" onclick={() => edit()}><Icon name="plus" size={16} /> Add rule</button>{/if}
</div>

<p class="muted intro">
	A rule keeps its VMs on <strong>different nodes</strong>, so one node going down takes at most one of them: the members of a
	cluster, a primary and its replica, two DNS servers. virtdock checks the rules whenever a VM migrates. A <strong>preferred</strong>
	rule warns; a <strong>required</strong> rule refuses the migration. On a small cluster, preferred rules still let maintenance move
	everything off a node for a while.
</p>

{#if !loaded}
	<div class="empty">Loading…</div>
{:else if rules.length === 0}
	<div class="card empty">
		<p>No placement rules yet.</p>
		{#if operator}<button class="btn" onclick={() => edit()}><Icon name="plus" size={16} /> Add the first rule</button>{/if}
	</div>
{:else}
	<div class="rules">
		{#each rules as r (r.id)}
			<section class="card rule" class:broken={r.broken.length > 0}>
				<div class="card-header">
					<Icon name="placement" />
					<h2 class="card-title">{r.name}</h2>
					<span class="badge" class:warn={r.strict}>{r.strict ? 'required' : 'preferred'}</span>
					<span class="spacer"></span>
					{#if operator}
						<button class="btn sm ghost" onclick={() => edit(r)}>Edit</button>
						<button class="btn sm ghost icon" aria-label="Delete rule {r.name}" title="Delete" onclick={() => ((delRule = r), (delOpen = true))}><Icon name="trash" size={15} /></button>
					{/if}
				</div>
				<div class="card-body">
					{#if r.broken.length}
						<div class="alert warn">
							<Icon name="alert" />
							<div>
								{#each r.broken as n (n)}
									<div>
										<strong>{nodeName(n)}</strong> has {r.where
											.filter((w) => w.node === n)
											.map((w) => w.vm)
											.join(' and ')}. Migrate one of them to another node.
									</div>
								{/each}
							</div>
						</div>
					{:else}
						<p class="ok"><Icon name="circle-check" size={15} /> Every VM is on its own node.</p>
					{/if}
					<ul class="where">
						{#each r.where as w (w.vm)}
							<li class:dup={w.node && r.broken.includes(w.node)}>
								<span class="mono">{w.vm}</span>
								{#if w.node}
									<a href="/nodes/{encodeURIComponent(w.node)}/vms/{encodeURIComponent(w.vm)}" class="muted">on {nodeName(w.node)}{w.running ? '' : ' (shut off)'}</a>
								{:else}
									<span class="muted">not on any online node</span>
								{/if}
							</li>
						{/each}
					</ul>
				</div>
			</section>
		{/each}
	</div>
{/if}

<Dialog bind:open title={editId ? `Edit rule ${name}` : 'Add a placement rule'}>
	<label class="field">
		<span>Name</span>
		<input class="input" bind:value={name} placeholder="e.g. k3s control plane" maxlength="80" />
	</label>
	<fieldset>
		<legend>Keep these VMs on different nodes <small class="muted">({picked.length} chosen)</small></legend>
		<input class="input" type="search" placeholder="Filter VMs…" aria-label="Filter VMs" bind:value={filter} />
		<div class="vmlist">
			{#each shown as v (v.name)}
				<label class="check">
					<input type="checkbox" checked={picked.includes(v.name)} onchange={() => toggle(v.name)} />
					<span class="mono">{v.name}</span>
					<small class="muted">{v.node ? `on ${v.node}${v.running ? '' : ' (shut off)'}` : 'not on any online node'}</small>
				</label>
			{:else}
				<p class="muted small">{vms.length ? 'No VM matches.' : 'Loading VMs…'}</p>
			{/each}
		</div>
	</fieldset>
	<fieldset>
		<legend>When a migration would put two of them on one node</legend>
		<label class="check"><input type="radio" bind:group={strict} value={false} /> <span>Warn <small class="muted">— preferred; the migration is allowed</small></span></label>
		<label class="check"><input type="radio" bind:group={strict} value={true} /> <span>Refuse the migration <small class="muted">— required; also blocks maintenance from moving them together</small></span></label>
	</fieldset>
	{#snippet footer()}
		<button class="btn" onclick={() => (open = false)}>Cancel</button>
		<button class="btn primary" disabled={saving || !name.trim() || picked.length < 2} onclick={save}>{saving ? 'Saving…' : 'Save rule'}</button>
	{/snippet}
</Dialog>

<Dialog bind:open={delOpen} title="Delete rule {delRule?.name}?">
	<p>The VMs stay where they are; virtdock just stops checking where they go.</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (delOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={remove}><Icon name="trash" size={14} /> Delete rule</button>
	{/snippet}
</Dialog>

<style>
	.intro {
		max-width: 52rem;
		margin: 0 0 1rem;
	}
	.rules {
		display: grid;
		gap: 1rem;
		grid-template-columns: repeat(auto-fill, minmax(min(100%, 24rem), 1fr));
	}
	.rule.broken {
		border-color: color-mix(in oklab, var(--warning) 55%, var(--border));
	}
	.card-title {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.ok {
		display: flex;
		align-items: center;
		gap: 0.35rem;
		margin: 0 0 0.6rem;
		color: var(--good-text, var(--good));
		font-size: 0.875rem;
	}
	.alert {
		margin-bottom: 0.6rem;
	}
	.where {
		list-style: none;
		margin: 0;
		padding: 0;
		display: grid;
		gap: 0.3rem;
		font-size: 0.875rem;
	}
	.where li {
		display: flex;
		gap: 0.5rem;
		flex-wrap: wrap;
		align-items: baseline;
	}
	.where li.dup .mono {
		color: var(--warning-text, var(--warning));
		font-weight: 600;
	}
	.vmlist {
		display: grid;
		gap: 0.15rem;
		max-height: 16rem;
		overflow-y: auto;
		margin-top: 0.5rem;
		padding-right: 0.25rem;
	}
	.vmlist .check {
		align-items: baseline;
	}
	.small {
		font-size: 0.8125rem;
	}
	fieldset + fieldset {
		margin-top: 0.75rem;
	}
</style>
