<script lang="ts">
	import { untrack } from 'svelte';
	import { hostApi, type Firewall, type FirewallZone, type NodeSummary } from '../api';
	import Icon from '../components/Icon.svelte';
	import StatusBadge from '../components/StatusBadge.svelte';
	import { session } from '../stores/session.svelte';
	import { succeeded } from '../stores/toast.svelte';

	let { node }: { node: NodeSummary } = $props();

	let fw = $state<Firewall | null>(null);
	const admin = $derived(session.can('admin'));
	let err = $state('');
	let busy = $state(false);
	async function load() {
		try {
			fw = await hostApi.firewall(node.id);
			err = '';
		} catch (e) {
			err = (e as Error).message;
		}
	}
	// Depend on the id only: the node object is replaced on every poll.
	const nodeId = $derived(node.id);
	$effect(() => {
		void nodeId;
		untrack(load);
	});

	let newService = $state<Record<string, string>>({});
	let newPort = $state<Record<string, string>>({});
	async function changeFw(z: FirewallZone, op: 'add' | 'remove', kind: 'service' | 'port', value: string) {
		if (!value) return;
		busy = true;
		const ok = await succeeded(
			() => hostApi.firewallChange(node.id, { zone: z.name, op, kind, value }),
			`${op === 'add' ? 'Allowed' : 'Removed'} ${value} in ${z.name}`
		);
		busy = false;
		if (ok) {
			newService[z.name] = '';
			newPort[z.name] = '';
			await load();
		}
	}
	const portOk = (p: string) => /^\d{1,5}(-\d{1,5})?\/(tcp|udp|sctp|dccp)$/.test(p);
</script>

{#if err}
	<div class="alert">{err}</div>
{:else if !fw}
	<div class="empty">Loading…</div>
{:else if fw.backend === 'none' || !fw.running}
	<div class="card empty">
		<Icon name="shield" size={32} />
		<p>{fw.message ?? 'No supported firewall found.'}</p>
		<p class="hint">virtdock manages <strong>firewalld</strong> (Fedora, RHEL, Debian/Ubuntu with firewalld installed). libvirt adds its own rules for virtual networks either way.</p>
	</div>
{:else}
	<div class="filters" style="margin-bottom:1rem">
		<StatusBadge status="running" label="firewalld running" />
		{#if !fw.writable}<span class="muted"><Icon name="alert" size={14} /> Read-only: the SSH user needs root or passwordless sudo to change rules.</span>{:else if !admin}<span class="muted">Only admins can change firewall rules.</span>{/if}
		<span class="spacer"></span>
		<button class="btn sm ghost" onclick={load} aria-label="Refresh"><Icon name="refresh" size={14} /></button>
	</div>
	<div class="grid">
		{#each fw.zones as z (z.name)}
			<div class="card lg-6">
				<div class="card-header">
					<h2 class="card-title">{z.name}</h2>
					{#if z.default}<span class="badge">default</span>{/if}
					{#if z.active}<span class="badge">active</span>{/if}
					<span class="spacer"></span>
					<span class="muted small">target {z.target}</span>
				</div>
				<div class="card-body">
					<dl class="info" style="padding:0 0 .75rem">
						<dt>Interfaces</dt><dd class="mono">{z.interfaces.join(', ') || '–'}</dd>
						{#if z.sources.length}<dt>Sources</dt><dd class="mono">{z.sources.join(', ')}</dd>{/if}
						<dt>Masquerade</dt><dd>{z.masquerade ? 'yes' : 'no'}{z.forward ? ' · forwarding' : ''}</dd>
					</dl>

					<div class="section-title">Allowed services</div>
					<div class="chips">
						{#each z.services as s (s)}
							<span class="chip">{s}{#if fw.writable && admin}<button aria-label="Remove {s}" disabled={busy} onclick={() => changeFw(z, 'remove', 'service', s)}><Icon name="x" size={12} /></button>{/if}</span>
						{:else}<span class="muted">none</span>{/each}
					</div>
					{#if fw.writable && admin}
						<form class="add" onsubmit={(e) => { e.preventDefault(); changeFw(z, 'add', 'service', newService[z.name]); }}>
							<input class="input" list="fw-services" placeholder="Add service, e.g. https" bind:value={newService[z.name]} aria-label="Service to allow in {z.name}" />
							<button class="btn sm" disabled={busy || !fw.services.includes(newService[z.name] ?? '')}><Icon name="plus" size={14} /> Allow</button>
						</form>
					{/if}

					<div class="section-title">Allowed ports</div>
					<div class="chips">
						{#each z.ports as p (p)}
							<span class="chip mono">{p}{#if fw.writable && admin}<button aria-label="Remove {p}" disabled={busy} onclick={() => changeFw(z, 'remove', 'port', p)}><Icon name="x" size={12} /></button>{/if}</span>
						{:else}<span class="muted">none</span>{/each}
					</div>
					{#if fw.writable && admin}
						<form class="add" onsubmit={(e) => { e.preventDefault(); changeFw(z, 'add', 'port', newPort[z.name]); }}>
							<input class="input mono" placeholder="8443/tcp or 6000-6010/udp" bind:value={newPort[z.name]} aria-label="Port to open in {z.name}" />
							<button class="btn sm" disabled={busy || !portOk(newPort[z.name] ?? '')}><Icon name="plus" size={14} /> Open</button>
						</form>
					{/if}

					{#if z.richRules.length}
						<div class="section-title">Rich rules</div>
						{#each z.richRules as r (r)}<div class="mono small rule">{r}</div>{/each}
					{/if}
				</div>
			</div>
		{/each}
	</div>
	<datalist id="fw-services">
		{#each fw.services as s (s)}<option value={s}></option>{/each}
	</datalist>
	<p class="hint">Changes are applied immediately and saved permanently (<code>firewall-cmd</code> runtime + <code>--permanent</code>). Be careful not to remove <code>ssh</code> from the zone virtdock connects through.</p>
{/if}

<style>
	.small {
		font-size: 0.75rem;
	}
	.add {
		display: flex;
		gap: 0.5rem;
		margin-top: 0.5rem;
	}
	.add .input {
		flex: 1;
		min-width: 0;
	}
	.rule {
		padding: 0.25rem 0;
		overflow-wrap: anywhere;
	}
	.empty :global(svg) {
		opacity: 0.5;
	}
</style>
