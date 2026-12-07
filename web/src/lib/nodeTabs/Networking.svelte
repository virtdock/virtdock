<script lang="ts">
	import { untrack } from 'svelte';
	import { hostApi, type HostInterface, type Lease, type Network, type NetworkSpec, type NodeSummary } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Dialog from '../components/Dialog.svelte';
	import Icon from '../components/Icon.svelte';
	import StatusBadge from '../components/StatusBadge.svelte';
	import { dateTime } from '../format';
	import { session } from '../stores/session.svelte';
	import { attempt, toasts } from '../stores/toast.svelte';

	const admin = $derived(session.can('admin'));
	let { node }: { node: NodeSummary } = $props();

	let nets = $state<Network[]>([]);
	let ifs = $state<HostInterface[]>([]);
	let err = $state('');
	let loaded = $state(false);
	async function load() {
		const [n, i] = await Promise.allSettled([hostApi.networks(node.id), hostApi.interfaces(node.id)]);
		if (n.status === 'fulfilled') nets = n.value;
		else err = n.reason.message;
		if (i.status === 'fulfilled') ifs = i.value;
		loaded = true;
	}
	// Depend on the id only: the node object is replaced on every poll.
	const nodeId = $derived(node.id);
	$effect(() => {
		void nodeId;
		untrack(load);
	});

	async function act(n: Network, action: string, msg: string) {
		await attempt(() => hostApi.networkAction(node.id, n.name, action), msg);
		await load();
	}

	const netCols: Column<Network>[] = [
		{ key: 'name', label: 'Name', primary: true, sort: (n) => n.name },
		{ key: 'mode', label: 'Mode', sort: (n) => n.mode },
		{ key: 'addr', label: 'Addressing' },
		{ key: 'bridge', label: 'Bridge' },
		{ key: 'state', label: 'State', sort: (n) => (n.active ? 0 : 1) },
		{ key: 'actions', label: 'Actions', actions: true }
	];
	const ifCols: Column<HostInterface>[] = [
		{ key: 'name', label: 'Interface', primary: true, sort: (i) => i.name },
		{ key: 'kind', label: 'Type', sort: (i) => i.kind },
		{ key: 'state', label: 'State', sort: (i) => i.state },
		{ key: 'addrs', label: 'Addresses' },
		{ key: 'mac', label: 'MAC' },
		{ key: 'master', label: 'Member of' }
	];
	const modeText: Record<string, string> = {
		nat: 'NAT', route: 'Routed', open: 'Open', isolated: 'Isolated', bridge: 'Host bridge', passthrough: 'Passthrough', private: 'Private', vepa: 'VEPA', hostdev: 'SR-IOV'
	};

	// ---- create ----
	let open = $state(false);
	let spec = $state<NetworkSpec>({ name: '', mode: 'nat', ipv4: '', dhcp: true, autostart: true });
	function openCreate() {
		// Suggest a free 192.168.x.0/24.
		const used = new Set(nets.map((n) => n.ipv4?.split('.').slice(0, 3).join('.')));
		let x = 100;
		while (used.has(`192.168.${x}`) && x < 254) x++;
		spec = { name: '', mode: 'nat', ipv4: `192.168.${x}.1/24`, dhcp: true, dhcpStart: '', dhcpEnd: '', autostart: true, bridge: '', forwardDev: '', domain: '' };
		open = true;
	}
	async function create() {
		const r = await attempt(() => hostApi.createNetwork(node.id, spec), `Network ${spec.name} created`);
		if (r !== undefined) {
			open = false;
			for (const w of r.warnings ?? []) toasts.push('error', w, 9000);
			await load();
		}
	}

	// ---- leases / delete ----
	let leasesFor = $state<Network | null>(null);
	let leases = $state<Lease[]>([]);
	let leasesOpen = $state(false);
	async function showLeases(n: Network) {
		leasesFor = n;
		leases = (await attempt(() => hostApi.leases(node.id, n.name))) ?? [];
		leasesOpen = true;
	}
	let del = $state<Network | null>(null);
	let delOpen = $state(false);
</script>

<div class="grid">
	<div class="card">
		<div class="card-header">
			<h2 class="card-title">Virtual networks</h2>
			<span class="spacer"></span>
			{#if session.can('admin')}<button class="btn sm primary" onclick={openCreate}><Icon name="plus" size={14} /> Create network</button>{/if}
		</div>
		{#if err}<div class="alert" style="margin:1rem">{err}</div>{/if}
		{#if loaded}
			<DataTable rows={nets} columns={netCols} key={(n) => n.name} caption="Virtual networks" empty="No virtual networks.">
				{#snippet cell(n, c)}
					{#if c.key === 'name'}
						<strong>{n.name}</strong>
						{#if n.autostart}<span class="badge">autostart</span>{/if}
						{#if !n.persistent}<span class="badge">transient</span>{/if}
					{:else if c.key === 'mode'}
						{modeText[n.mode] ?? n.mode}{#if n.forwardDev} <span class="muted">via {n.forwardDev}</span>{/if}
					{:else if c.key === 'addr'}
						{#if n.ipv4}<span class="mono">{n.ipv4}</span>{/if}
						{#if n.ipv6}<div class="mono">{n.ipv6}</div>{/if}
						{#if n.dhcpStart}<div class="muted small">DHCP {n.dhcpStart} – {n.dhcpEnd}</div>{/if}
						{#if !n.ipv4 && !n.ipv6}<span class="muted">–</span>{/if}
					{:else if c.key === 'bridge'}
						<span class="mono">{n.bridge || '–'}</span>
					{:else if c.key === 'state'}
						<StatusBadge status={n.active ? 'running' : 'shutoff'} label={n.active ? 'Active' : 'Inactive'} />
					{:else if c.key === 'actions'}
						<div class="toolbar">
							{#if n.active}
								{#if admin}<button class="btn sm" onclick={() => act(n, 'stop', `Stopped ${n.name}`)}><Icon name="stop" size={14} /> Stop</button>{/if}
								{#if n.dhcpStart}<button class="btn sm" onclick={() => showLeases(n)}><Icon name="network" size={14} /> Leases</button>{/if}
							{:else if admin}
								<button class="btn sm" onclick={() => act(n, 'start', `Started ${n.name}`)}><Icon name="play" size={14} /> Start</button>
							{/if}
							{#if admin}
							<button class="btn sm" onclick={() => act(n, n.autostart ? 'noautostart' : 'autostart', `Autostart ${n.autostart ? 'off' : 'on'}`)}>{n.autostart ? 'Disable' : 'Enable'} autostart</button>
							<button class="btn sm danger" disabled={n.active} title={n.active ? 'Stop the network first' : 'Delete'} onclick={() => { del = n; delOpen = true; }}><Icon name="trash" size={14} /></button>
							{/if}
						</div>
					{/if}
				{/snippet}
			</DataTable>
		{:else}
			<div class="empty">Loading…</div>
		{/if}
	</div>

	<div class="card">
		<div class="card-header"><h2 class="card-title">Host interfaces</h2><span class="spacer"></span><button class="btn sm ghost" onclick={load} aria-label="Refresh"><Icon name="refresh" size={14} /></button></div>
		<DataTable rows={ifs} columns={ifCols} key={(i) => i.name} search={(i) => `${i.name} ${i.kind} ${i.addrs.join(' ')}`} caption="Host interfaces" empty={node.capabilities.exec ? 'No interfaces.' : 'Not available over a plain TCP connection.'}>
			{#snippet cell(i, c)}
				{#if c.key === 'name'}<strong class="mono">{i.name}</strong>
				{:else if c.key === 'kind'}{i.kind}
				{:else if c.key === 'state'}<StatusBadge status={i.state === 'up' ? 'running' : i.state === 'down' ? 'shutoff' : i.state} label={i.state} />
				{:else if c.key === 'addrs'}{#each i.addrs as a (a)}<div class="mono">{a}</div>{:else}<span class="muted">–</span>{/each}
				{:else if c.key === 'mac'}<span class="mono">{i.mac ?? '–'}</span> <span class="muted small">MTU {i.mtu}</span>
				{:else if c.key === 'master'}{i.master ?? '–'}
				{/if}
			{/snippet}
		</DataTable>
	</div>
</div>
<p class="hint">Host interfaces are read-only here; configure bridges and bonds with NetworkManager, systemd-networkd or netplan on the host.</p>

<Dialog bind:open title="Create virtual network">
	<form id="netform" onsubmit={(e) => { e.preventDefault(); create(); }}>
		<div class="form-grid">
			<label class="field"><span>Name</span><input class="input" bind:value={spec.name} required pattern="[A-Za-z0-9][A-Za-z0-9_.+\-]*" placeholder="lab" /></label>
			<label class="field">
				<span>Mode</span>
				<select class="input" bind:value={spec.mode}>
					<option value="nat">NAT — VMs reach out through the host</option>
					<option value="route">Routed — VMs reachable via a route</option>
					<option value="open">Open — no firewall rules from libvirt</option>
					<option value="isolated">Isolated — VMs and host only</option>
					<option value="bridge">Bridge — use an existing host bridge</option>
				</select>
			</label>
		</div>
		{#if spec.mode === 'bridge'}
			<label class="field">
				<span>Host bridge</span>
				<select class="input" bind:value={spec.bridge}>
					{#each ifs.filter((i) => i.kind === 'bridge' && !i.name.startsWith('virbr')) as b (b.name)}<option value={b.name}>{b.name} {b.addrs[0] ?? ''}</option>{/each}
				</select>
			</label>
		{:else}
			<div class="form-grid">
				<label class="field"><span>IPv4 address / prefix</span><input class="input mono" bind:value={spec.ipv4} placeholder="192.168.100.1/24" /></label>
				{#if spec.mode === 'nat' || spec.mode === 'route'}
					<label class="field">
						<span>Uplink <small>(optional)</small></span>
						<select class="input" bind:value={spec.forwardDev}>
							<option value="">any</option>
							{#each ifs.filter((i) => i.kind !== 'loopback' && !i.name.startsWith('vnet') && !i.name.startsWith('virbr')) as i (i.name)}<option value={i.name}>{i.name}</option>{/each}
						</select>
					</label>
				{/if}
				<label class="field"><span>DNS domain <small>(optional)</small></span><input class="input" bind:value={spec.domain} placeholder="lab.internal" /></label>
			</div>
			<label class="check"><input type="checkbox" bind:checked={spec.dhcp} /> <span>DHCP server</span></label>
			{#if spec.dhcp}
				<div class="form-grid">
					<label class="field"><span>Range start <small>(optional)</small></span><input class="input mono" bind:value={spec.dhcpStart} placeholder=".2" /></label>
					<label class="field"><span>Range end <small>(optional)</small></span><input class="input mono" bind:value={spec.dhcpEnd} placeholder=".254" /></label>
				</div>
			{/if}
		{/if}
		<label class="check"><input type="checkbox" bind:checked={spec.autostart} /> <span>Start with the host</span></label>
	</form>
	{#snippet footer()}
		<button class="btn" onclick={() => (open = false)}>Cancel</button>
		<button class="btn primary" form="netform" disabled={!spec.name}>Create</button>
	{/snippet}
</Dialog>

<Dialog bind:open={leasesOpen} title="DHCP leases on {leasesFor?.name}">
	{#if leases.length === 0}
		<p class="muted" style="margin:0">No active leases.</p>
	{:else}
		<table class="leases">
			<thead><tr><th>IP</th><th>Hostname</th><th>MAC</th><th>Expires</th></tr></thead>
			<tbody>
				{#each leases as l (l.mac + l.ip)}
					<tr><td class="mono">{l.ip}/{l.prefix}</td><td>{l.hostname ?? '–'}</td><td class="mono">{l.mac}</td><td>{dateTime(l.expiry * 1000)}</td></tr>
				{/each}
			</tbody>
		</table>
	{/if}
</Dialog>

<Dialog bind:open={delOpen} title="Delete network {del?.name}?">
	<p style="margin:0">The network definition is removed. VMs with interfaces on it will fail to start until they are reconnected.</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (delOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={() => { delOpen = false; if (del) act(del, 'delete', `Deleted ${del.name}`); }}>Delete</button>
	{/snippet}
</Dialog>

<style>
	.small {
		font-size: 0.75rem;
	}
	.leases {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.8125rem;
	}
	.leases th,
	.leases td {
		text-align: left;
		padding: 0.35rem 0.5rem;
		border-bottom: 1px solid var(--border);
	}
	.leases th {
		color: var(--text-muted);
		font-weight: 500;
	}
	@media (max-width: 480px) {
		.leases th:nth-child(3),
		.leases td:nth-child(3) {
			display: none;
		}
	}
</style>
