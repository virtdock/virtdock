<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type NodeSummary } from '../api';
	import { pct } from '../format';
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

	const active = $derived(domState === 'running' || domState === 'paused');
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

	async function migrate() {
		if (!ready) return;
		busy = true;
		const dest = mode === 'node' ? { target } : { destURI: destURI.trim() };
		const job = await attempt(() =>
			api.migrate(node.id, name, { ...dest, live: active && live, persistent, undefineSource, copyStorage: active ? copyStorage : '' })
		);
		busy = false;
		if (job) {
			open = false;
			toasts.push('info', `${job.title} started`);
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
			{:else}
				<p class="muted small">The VM is {domState}: only its definition is moved (offline migration).</p>
			{/if}
		</fieldset>

		<fieldset>
			<legend>Storage</legend>
			<label class="check"><input type="radio" bind:group={copyStorage} value="" /> <span>Storage is on a shared location <small class="muted">— NFS, Ceph, iSCSI…</small></span></label>
			<label class="check" class:dim={!active}>
				<input type="radio" bind:group={copyStorage} value="all" disabled={!active} />
				<span>Copy storage <small class="muted">— mirror the disks over the network</small></span>
			</label>
			<label class="check" class:dim={!active}>
				<input type="radio" bind:group={copyStorage} value="inc" disabled={!active} />
				<span>Copy changes only <small class="muted">— the base image already exists on the destination</small></span>
			</label>
			{#if copyStorage}
				<p class="hint">
					The destination needs a storage pool at the same path (e.g. <code>/var/lib/libvirt/images</code>) with enough free space;
					libvirt creates the disk files there. This can take a long time for large disks.
				</p>
			{:else if !active}
				<p class="hint">Disks of a shut-off VM are not copied. Move them yourself, or start the VM to copy storage.</p>
			{/if}
		</fieldset>

		<fieldset>
			<legend>Afterwards</legend>
			<label class="check" class:dim={!active}><input type="checkbox" bind:checked={persistent} disabled={!active} /> <span>Keep the VM defined on the destination</span></label>
			<label class="check"><input type="checkbox" bind:checked={undefineSource} /> <span>Remove the definition from {node.name}</span></label>
			{#if !persistent && !undefineSource}
				<p class="hint">Temporary migration: the VM runs on the destination until it shuts down, then exists only on {node.name} again.</p>
			{/if}
		</fieldset>

		<p class="muted note">
			Peer-to-peer migration: libvirtd on {node.name} connects to the destination directly. Both hosts need a compatible CPU
			and the same networks/bridges the VM uses.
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
</style>
