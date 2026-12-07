<script lang="ts">
	import { hostApi, vmApi, type HostInterface, type Network, type NICSpec, type VMInterface } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Dialog from '../components/Dialog.svelte';
	import Icon from '../components/Icon.svelte';
	import { change, isRunning, type VMProps } from './util';
	import { session } from '../stores/session.svelte';
	const operator = $derived(session.can('operator'));

	let { node, vm, reload }: VMProps = $props();

	const columns: Column<VMInterface>[] = [
		{ key: 'mac', label: 'MAC address', primary: true, sort: (i) => i.mac },
		{ key: 'source', label: 'Connected to', sort: (i) => i.source },
		{ key: 'model', label: 'Model' },
		{ key: 'ips', label: 'IP addresses' },
		{ key: 'link', label: 'Link' },
		{ key: 'actions', label: 'Actions', actions: true }
	];

	let addOpen = $state(false);
	let networks = $state<Network[]>([]);
	let hostIfs = $state<HostInterface[]>([]);
	let spec = $state<NICSpec>({ type: 'network', source: '', model: 'virtio', mac: '' });
	const bridges = $derived(hostIfs.filter((i) => i.kind === 'bridge'));
	const physical = $derived(hostIfs.filter((i) => ['ethernet', 'bond', 'vlan'].includes(i.kind)));

	async function openAdd() {
		[networks, hostIfs] = await Promise.all([hostApi.networks(node.id).catch(() => []), hostApi.interfaces(node.id).catch(() => [])]);
		spec = { type: 'network', source: networks.find((n) => n.active)?.name ?? '', model: 'virtio', mac: '', mode: 'bridge' };
		addOpen = true;
	}
	$effect(() => {
		// Keep the source valid when switching type.
		const opts = spec.type === 'network' ? networks.map((n) => n.name) : spec.type === 'bridge' ? bridges.map((b) => b.name) : physical.map((p) => p.name);
		if (!opts.includes(spec.source)) spec.source = opts[0] ?? '';
	});
	async function add() {
		const ok = await change(() => vmApi.addNIC(node.id, vm.name, spec), 'Network interface added', reload);
		if (ok) addOpen = false;
	}

	let rm = $state<VMInterface | null>(null);
	let rmOpen = $state(false);
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Network interfaces</h2>
		<span class="spacer"></span>
		{#if operator}<button class="btn sm primary" onclick={openAdd}><Icon name="plus" size={14} /> Add interface</button>{/if}
	</div>
	<DataTable rows={vm.interfaces} {columns} key={(i) => i.mac} caption="Network interfaces" empty="No network interfaces.">
		{#snippet cell(i, c)}
			{#if c.key === 'mac'}
				<span class="mono">{i.mac}</span>
			{:else if c.key === 'source'}
				<span class="badge">{i.type}</span> <strong>{i.source}</strong>{#if i.mode} <span class="muted">({i.mode})</span>{/if}
				{#if i.target}<div class="muted mono small">host: {i.target}</div>{/if}
			{:else if c.key === 'model'}
				{i.model ?? '–'}
			{:else if c.key === 'ips'}
				{#each i.ips.filter((a) => !a.startsWith('fe80')) as a (a)}<div class="mono">{a}</div>{:else}<span class="muted">–</span>{/each}
			{:else if c.key === 'link'}
				<label class="check" style="margin:0">
					<input type="checkbox" checked={i.linkState !== 'down'} onchange={(e) => change(() => vmApi.link(node.id, vm.name, i.mac, (e.target as HTMLInputElement).checked), `Link ${(e.target as HTMLInputElement).checked ? 'up' : 'down'}`, reload)} />
					<span>{i.linkState === 'down' ? 'down (unplugged)' : 'up'}</span>
				</label>
			{:else if c.key === 'actions'}
				{#if operator}<button class="btn sm danger" onclick={() => { rm = i; rmOpen = true; }}><Icon name="trash" size={14} /> Remove</button>{/if}
			{/if}
		{/snippet}
	</DataTable>
</div>
{#if isRunning(vm.state) && !vm.agentOnline}<p class="hint">IP addresses come from the QEMU guest agent, or from DHCP leases of libvirt networks. Install <code>qemu-guest-agent</code> in the guest for complete information.</p>{/if}

<Dialog bind:open={addOpen} title="Add network interface">
	<div class="seg" role="radiogroup" aria-label="Interface type" style="margin-bottom:1rem">
		<button role="radio" aria-checked={spec.type === 'network'} class:on={spec.type === 'network'} onclick={() => (spec.type = 'network')}>Virtual network</button>
		{#if session.can('admin')}
			<button role="radio" aria-checked={spec.type === 'bridge'} class:on={spec.type === 'bridge'} onclick={() => (spec.type = 'bridge')}>Host bridge</button>
			<button role="radio" aria-checked={spec.type === 'direct'} class:on={spec.type === 'direct'} onclick={() => (spec.type = 'direct')}>Direct (macvtap)</button>
		{/if}
	</div>
	<div class="form-grid">
		<label class="field">
			<span>{spec.type === 'network' ? 'Network' : spec.type === 'bridge' ? 'Bridge' : 'Host interface'}</span>
			<select class="input" bind:value={spec.source}>
				{#if spec.type === 'network'}
					{#each networks as n (n.name)}<option value={n.name}>{n.name} — {n.mode}{n.ipv4 ? ' ' + n.ipv4 : ''}{n.active ? '' : ' (inactive)'}</option>{/each}
				{:else if spec.type === 'bridge'}
					{#each bridges as b (b.name)}<option value={b.name}>{b.name} {b.addrs[0] ?? ''}</option>{/each}
				{:else}
					{#each physical as p (p.name)}<option value={p.name}>{p.name} ({p.kind})</option>{/each}
				{/if}
			</select>
		</label>
		{#if spec.type === 'direct'}
			<label class="field">
				<span>Mode</span>
				<select class="input" bind:value={spec.mode}>
					<option value="bridge">bridge</option>
					<option value="vepa">vepa</option>
					<option value="private">private</option>
					<option value="passthrough">passthrough</option>
				</select>
			</label>
		{/if}
		<label class="field">
			<span>Model</span>
			<select class="input" bind:value={spec.model}>
				<option value="virtio">virtio (Linux, Windows with drivers)</option>
				<option value="e1000e">e1000e (Windows without drivers)</option>
				<option value="rtl8139">rtl8139 (legacy)</option>
			</select>
		</label>
		<label class="field">
			<span>MAC address <small>(optional)</small></span>
			<input class="input mono" bind:value={spec.mac} placeholder="generated" />
		</label>
	</div>
	{#if spec.type === 'direct'}<p class="hint">With macvtap the VM is on the physical LAN, but the host itself cannot reach it over that interface.</p>{/if}
	{#if spec.type === 'bridge' && bridges.length === 0}<p class="hint">No bridges found on the host. Create one (e.g. <code>br0</code>) with NetworkManager or systemd-networkd first.</p>{/if}
	{#snippet footer()}
		<button class="btn" onclick={() => (addOpen = false)}>Cancel</button>
		<button class="btn primary" disabled={!spec.source} onclick={add}>Add</button>
	{/snippet}
</Dialog>

<Dialog bind:open={rmOpen} title="Remove interface {rm?.mac}?">
	<p style="margin:0">The interface is unplugged from {vm.name}{isRunning(vm.state) ? ' immediately' : ''}.</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (rmOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={() => { rmOpen = false; if (rm) change(() => vmApi.removeNIC(node.id, vm.name, rm!.mac), 'Interface removed', reload); }}>Remove</button>
	{/snippet}
</Dialog>

<style>
	.small {
		font-size: 0.75rem;
	}
</style>
