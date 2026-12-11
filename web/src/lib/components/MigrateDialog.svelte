<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type MigratePlan, type NodeSummary } from '../api';
	import { bytes, pct } from '../format';
	import { session } from '../stores/session.svelte';
	import { attempt, toasts } from '../stores/toast.svelte';
	import Dialog from './Dialog.svelte';
	import Icon from './Icon.svelte';

	let {
		open = $bindable(false),
		node,
		name,
		domState
	}: { open?: boolean; node: NodeSummary; name: string; domState: string } = $props();

	let targets = $state<NodeSummary[]>([]);
	let loaded = $state(false);
	let target = $state('');
	// 'node': a virtdock node; 'uri': a libvirt host virtdock doesn't manage.
	let mode = $state<'node' | 'uri'>('node');
	let destURI = $state('');
	let live = $state(true);
	let persistent = $state(true);
	let undefineSource = $state(true);
	let copyStorage = $state<'' | 'all' | 'inc'>('');
	let busy = $state(false);
	// What virtdock found about the disks on both hosts, for the chosen target.
	let plan = $state<MigratePlan | null>(null);
	let planBusy = $state(false);
	let planErr = $state('');
	let planSeq = 0;

	const active = $derived(domState === 'running' || domState === 'paused');
	// Disks of a shut-off VM can be copied too (virtdock starts it paused for
	// the copy), but only to a virtdock node: it turns the VM off there after.
	const canCopy = $derived(active || mode === 'node');
	const targetName = $derived(targets.find((t) => t.id === target)?.name ?? 'the target');
	const label = { '': 'shared storage', all: 'Copy storage', inc: 'Copy changes only' } as const;
	// libvirt's own scheme list; the backend validates the URI fully.
	const uriOk = $derived(/^(qemu(\+(ssh|libssh2?|tcp|tls))?|mock):\/\/[^/\s]+(\/(system|session))?(\?\S*)?$/.test(destURI.trim()));
	const uriErr = $derived(
		destURI.trim() === '' ? '' : uriOk ? (/^mock:/.test(destURI) || /\/(system|session)/.test(destURI) ? '' : 'Add /system to the end') : 'Expected e.g. qemu+ssh://root@host/system'
	);
	const ready = $derived(mode === 'node' ? !!target : uriOk && !uriErr);

	$effect(() => {
		if (!open) return;
		// Only re-run when the dialog opens, not on every node update.
		untrack(() => {
			// Always start on the node view; a typed URI is kept for next time.
			mode = 'node';
			live = active;
			copyStorage = '';
			plan = null;
			loaded = false;
			attempt(() => api.migrationTargets(node.id)).then((t) => {
				targets = t ?? [];
				target = targets[0]?.id ?? '';
				loaded = true;
			});
		});
	});

	// Offline migration (a shut-off VM) only moves the definition, so it
	// must become persistent on the destination.
	$effect(() => {
		if (!active) persistent = true;
	});

	// Look at the disks on both hosts whenever the target changes, and
	// preselect the storage mode that fits them.
	$effect(() => {
		if (!open || mode !== 'node' || !target) return;
		const seq = ++planSeq;
		const tgt = target;
		untrack(() => {
			planBusy = true;
			planErr = '';
			api.migratePlan(node.id, name, tgt).then(
				(p) => {
					if (seq !== planSeq) return;
					plan = p;
					copyStorage = p.suggested;
					planBusy = false;
				},
				(e: Error) => {
					if (seq !== planSeq) return;
					plan = null;
					planErr = e.message;
					planBusy = false;
				}
			);
		});
	});

	// Leaving the node view: a shut-off VM's disks can't be copied to a URI.
	$effect(() => {
		if (!canCopy) untrack(() => (copyStorage = ''));
	});

	function diskWhere(d: MigratePlan['disks'][number]): string {
		if (d.shared) return `shared (${d.poolType === 'network' ? 'network disk' : `${d.poolType} pool ${d.pool}`})`;
		const here = d.pool ? `${d.poolType} pool ${d.pool}` : 'not in a pool';
		if (d.onTarget) return `${here} · already on ${targetName}`;
		return `${here} · ${d.targetPool ? `→ pool ${d.targetPool} on ${targetName}` : `no pool for it on ${targetName}`}`;
	}

	async function migrate() {
		if (!ready) return;
		busy = true;
		const dest = mode === 'node' ? { target } : { destURI: destURI.trim() };
		const job = await attempt(() =>
			api.migrate(node.id, name, { ...dest, live: active && live, persistent, undefineSource, copyStorage: canCopy ? copyStorage : '' })
		);
		busy = false;
		if (job) {
			open = false;
			toasts.push('info', `${job.title} started. Follow it on the VM page or under Tasks.`);
		}
	}
</script>

<Dialog bind:open title="Migrate {name}">
	<label class="field">
		<span>From</span>
		<input class="input" disabled value={node.name} />
	</label>

	{#if mode === 'node'}
		{#if !loaded}
			<p class="muted">Looking for target nodes…</p>
		{:else if targets.length === 0}
			<div class="alert info">No other virtdock node is online to migrate to.</div>
		{:else}
			<label class="field">
				<span>To</span>
				<select class="input" bind:value={target}>
					{#each targets as t (t.id)}
						<option value={t.id}>{t.name} — {t.domains.running} VMs, CPU {pct(t.latest?.cpu, 0)}, mem {pct(t.latest?.mem, 0)}</option>
					{/each}
				</select>
			</label>
		{/if}
		{#if loaded && session.can('admin')}
			<button class="linkish" onclick={() => (mode = 'uri')}>Migrate to a host outside virtdock…</button>
		{/if}
	{:else}
		<label class="field">
			<span>Destination URI</span>
			<!-- svelte-ignore a11y_autofocus -->
			<input class="input mono" bind:value={destURI} placeholder="qemu+ssh://root@192.0.2.16/system" autocomplete="off" spellcheck="false" autofocus />
			{#if uriErr}<small class="err">{uriErr}</small>{/if}
		</label>
		<p class="hint">
			<strong>{node.name}</strong> connects to this URI itself (as the libvirtd user, usually root), so it needs SSH key or TLS
			access to the destination. virtdock cannot check the destination beforehand; errors show up in the job.
		</p>
	{/if}

	{#if mode === 'uri' || targets.length > 0}
		<fieldset>
			<legend>Mode</legend>
			{#if active}
				<label class="check"><input type="checkbox" bind:checked={live} /> <span>Live migration <small class="muted">— keep the VM running while memory is copied</small></span></label>
			{:else if copyStorage}
				<p class="muted small">
					The VM is {domState}. virtdock starts it paused (the guest OS doesn't run, so the disks don't change), copies the disks,
					and leaves it shut off on {targetName}.
				</p>
			{:else}
				<p class="muted small">The VM is {domState}: only its definition is moved (offline migration). Its disks must already be reachable from {mode === 'node' ? targetName : 'the destination'}.</p>
			{/if}
		</fieldset>

		<fieldset>
			<legend>Storage</legend>
			{#if mode === 'node'}
				{#if planBusy && !plan}
					<p class="muted small">Checking the disks on both hosts…</p>
				{:else if planErr}
					<p class="muted small">Couldn't check the disks ({planErr}); choose yourself.</p>
				{:else if plan && plan.disks.length > 0}
					<ul class="disks">
						{#each plan.disks as d (d.target + d.path)}
							<li>
								<span class="mono">{d.target}</span>
								<span class="mono path" title={d.path}>{d.path}</span>
								<small class="muted">{diskWhere(d)}{d.allocation ? ` · ${bytes(d.allocation)}` : ''}{d.backing ? ` · base image ${d.backingOnTarget ? 'on both' : 'only here'}` : ''}</small>
							</li>
						{/each}
					</ul>
				{/if}
			{/if}
			<label class="check">
				<input type="radio" bind:group={copyStorage} value="" />
				<span>Storage is on a shared location <small class="muted">— NFS, Ceph, iSCSI…</small>{#if plan?.suggested === ''}<span class="rec">fits</span>{/if}</span>
			</label>
			<label class="check" class:dim={!canCopy}>
				<input type="radio" bind:group={copyStorage} value="all" disabled={!canCopy} />
				<span>Copy storage <small class="muted">— mirror the disks over the network</small>{#if plan?.suggested === 'all'}<span class="rec">fits</span>{/if}</span>
			</label>
			<label class="check" class:dim={!canCopy}>
				<input type="radio" bind:group={copyStorage} value="inc" disabled={!canCopy} />
				<span>Copy changes only <small class="muted">— the base image already exists on the destination</small>{#if plan?.suggested === 'inc'}<span class="rec">fits</span>{/if}</span>
			</label>
			{#if plan && mode === 'node' && copyStorage !== plan.suggested}
				<p class="hint">For these disks, <strong>{label[plan.suggested]}</strong> fits better.</p>
			{/if}
			{#if copyStorage && !plan}
				<p class="hint">
					The destination needs a storage pool at the same path (e.g. <code>/var/lib/libvirt/images</code>) with enough free space;
					libvirt creates the disk files there. This can take a long time for large disks.
				</p>
			{:else if !canCopy && !active}
				<p class="hint">A shut-off VM's disks can only be copied to a virtdock node. Move them yourself, or pick a node.</p>
			{/if}
		</fieldset>

		{#if mode === 'node' && target}
			<fieldset>
				<legend>Checks</legend>
				{#if planBusy && !plan}
					<p class="muted small">Checking CPU, machine type, networks, storage and placement rules on both nodes…</p>
				{:else if plan && plan.issues.length === 0}
					<p class="ok small"><Icon name="circle-check" size={15} /> CPU, machine type, firmware, networks, storage and placement rules all fit {targetName}.</p>
				{:else if plan}
					{#each plan.issues as i, n (n)}
						<div class="alert" class:warn={i.level === 'warn'} role={i.level === 'error' ? 'alert' : undefined}>
							<Icon name={i.level === 'error' ? 'circle-x' : 'alert'} />
							<div>{i.msg}</div>
						</div>
					{/each}
				{/if}
			</fieldset>
		{/if}

		<fieldset>
			<legend>Afterwards</legend>
			<label class="check" class:dim={!active}><input type="checkbox" bind:checked={persistent} disabled={!active} /> <span>Keep the VM defined on the destination</span></label>
			<label class="check"><input type="checkbox" bind:checked={undefineSource} /> <span>Remove the definition from {node.name}</span></label>
			{#if !persistent && !undefineSource}
				<p class="hint">Temporary migration: the VM runs on the destination until it shuts down, then exists only on {node.name} again.</p>
			{/if}
		</fieldset>

		<p class="muted note">
			Peer-to-peer migration: libvirtd on {node.name} connects to the destination directly.{mode === 'uri'
				? ' virtdock cannot check a host outside virtdock: it needs a CPU that runs the VM, and the same networks and bridges.'
				: ''}
		</p>
	{/if}

	{#snippet footer()}
		{#if mode === 'uri'}
			<button class="btn" onclick={() => (mode = 'node')}><Icon name="chevron-left" size={16} /> Back</button>
		{:else}
			<button class="btn" onclick={() => (open = false)}>Cancel</button>
		{/if}
		<button class="btn primary" disabled={!ready || busy} onclick={migrate}><Icon name="migrate" size={16} /> {busy ? 'Starting…' : 'Migrate'}</button>
	{/snippet}
</Dialog>

<style>
	.note {
		font-size: 0.75rem;
		margin: 0.75rem 0 0;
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
	.linkish {
		all: unset;
		cursor: pointer;
		font-size: 0.8rem;
		color: var(--text-muted);
		text-decoration: underline dotted;
		text-underline-offset: 3px;
		margin-top: 0.25rem;
	}
	.linkish:hover,
	.linkish:focus-visible {
		color: var(--accent);
	}
	.linkish:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: 2px;
	}
	.dim {
		opacity: 0.55;
	}
	.err {
		color: var(--critical-text);
		font-size: 0.75rem;
	}
	.hint {
		margin: 0.35rem 0 0;
	}
	.disks {
		list-style: none;
		padding: 0;
		margin: 0 0 0.5rem;
		display: grid;
		gap: 0.35rem;
	}
	.disks li {
		display: grid;
		grid-template-columns: auto 1fr;
		column-gap: 0.5rem;
		font-size: 0.8rem;
	}
	.disks small {
		grid-column: 2;
	}
	.path {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.rec {
		margin-left: 0.4rem;
		font-size: 0.7rem;
		padding: 0 0.35rem;
		border-radius: 999px;
		border: 1px solid color-mix(in oklab, var(--accent) 45%, var(--border));
		color: var(--accent);
	}
	.alert {
		margin-top: 0.5rem;
		font-size: 0.8rem;
	}
	.small {
		font-size: 0.8125rem;
	}
	.ok {
		display: flex;
		align-items: center;
		gap: 0.35rem;
		margin: 0;
		color: var(--good-text, var(--good));
	}
</style>
