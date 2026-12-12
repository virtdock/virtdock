<script lang="ts">
	import { untrack } from 'svelte';
	import { hostApi, type NodeSummary, type Pool, type PoolSpec, type Volume } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Dialog from '../components/Dialog.svelte';
	import Icon from '../components/Icon.svelte';
	import ImageImport from '../components/ImageImport.svelte';
	import Meter from '../components/Meter.svelte';
	import StatusBadge from '../components/StatusBadge.svelte';
	import { bytes } from '../format';
	import { session } from '../stores/session.svelte';
	import { attempt, succeeded } from '../stores/toast.svelte';

	const admin = $derived(session.can('admin'));
	const operator = $derived(session.can('operator'));
	let { node }: { node: NodeSummary } = $props();
	const GiB = 1024 ** 3;

	let pools = $state<Pool[]>([]);
	let err = $state('');
	let loaded = $state(false);
	let selected = $state('');
	let volumes = $state<Volume[]>([]);
	let volErr = $state('');

	async function load() {
		try {
			pools = await hostApi.pools(node.id);
			err = '';
			if (!pools.some((p) => p.name === selected)) selected = pools.find((p) => p.active)?.name ?? '';
		} catch (e) {
			err = (e as Error).message;
		}
		loaded = true;
	}
	async function loadVolumes() {
		if (!selected) return (volumes = []);
		try {
			volumes = await hostApi.volumes(node.id, selected);
			volErr = '';
		} catch (e) {
			volumes = [];
			volErr = (e as Error).message;
		}
	}
	// Depend on the id only: the node object is replaced on every poll.
	const nodeId = $derived(node.id);
	$effect(() => {
		void nodeId;
		untrack(load);
	});
	$effect(() => {
		void selected;
		loadVolumes();
	});

	async function act(p: Pool, action: string, msg: string) {
		await attempt(() => hostApi.poolAction(node.id, p.name, action), msg);
		await load();
		if (p.name === selected) await loadVolumes();
	}

	// Pools that are a folder on a filesystem report the whole filesystem's
	// size and use, so other files on it (the OS, the rest of a NAS) count too.
	const onFilesystem = (type: string) => ['dir', 'fs', 'netfs', 'gluster'].includes(type);

	const poolCols: Column<Pool>[] = [
		{ key: 'name', label: 'Pool', primary: true, sort: (p) => p.name },
		{ key: 'type', label: 'Type', sort: (p) => p.type },
		{ key: 'path', label: 'Location' },
		{ key: 'usage', label: 'Usage', sort: (p) => (p.capacity ? p.allocation / p.capacity : 0) },
		{ key: 'free', label: 'Free', align: 'right', sort: (p) => p.available },
		{ key: 'state', label: 'State' },
		{ key: 'actions', label: 'Actions', actions: true }
	];
	const volCols: Column<Volume>[] = [
		{ key: 'name', label: 'Volume', primary: true, sort: (v) => v.name },
		{ key: 'format', label: 'Format', sort: (v) => v.format },
		{ key: 'size', label: 'Size', align: 'right', sort: (v) => v.capacity },
		{ key: 'alloc', label: 'On disk', align: 'right', sort: (v) => v.allocation },
		{ key: 'used', label: 'Used by' },
		{ key: 'actions', label: 'Actions', actions: true }
	];

	// ---- create pool ----
	let poolOpen = $state(false);
	let spec = $state<PoolSpec>({ name: '', type: 'dir', path: '', nfsVersion: '3', build: true, autostart: true });
	let devices = $state('');
	$effect(() => {
		if (spec.type === 'dir' && spec.name && (!spec.path || spec.path.startsWith('/var/lib/libvirt/images/'))) spec.path = `/var/lib/libvirt/images/${spec.name}`;
		if (spec.type === 'netfs' && spec.name && (!spec.path || spec.path.startsWith('/mnt/'))) spec.path = `/mnt/${spec.name}`;
	});
	async function createPool() {
		const s = { ...spec, nfsVersion: spec.type === 'netfs' ? spec.nfsVersion : '', devices: devices.split(/[\s,]+/).filter(Boolean) };
		const ok = await succeeded(() => hostApi.createPool(node.id, s), `Pool ${spec.name} created`);
		if (ok) {
			poolOpen = false;
			selected = spec.name;
			await load();
		}
	}

	// ---- create volume ----
	let volOpen = $state(false);
	let vName = $state('');
	let vSize = $state(20);
	let vFormat = $state('qcow2');
	async function createVolume() {
		const r = await attempt(() => hostApi.createVolume(node.id, selected, { name: vName, sizeBytes: Math.round(vSize * GiB), format: vFormat }), `Volume ${vName} created`);
		if (r) {
			volOpen = false;
			await loadVolumes();
			await load();
		}
	}
	let delVol = $state<Volume | null>(null);
	let delVolOpen = $state(false);
	let delPool = $state<Pool | null>(null);
	let delPoolOpen = $state(false);
	const sel = $derived(pools.find((p) => p.name === selected));
</script>

<div class="grid">
	<div class="card">
		<div class="card-header">
			<h2 class="card-title">Storage pools</h2>
			<span class="spacer"></span>
			{#if admin}<button class="btn sm primary" onclick={() => { spec = { name: '', type: 'dir', path: '', build: true, autostart: true, host: '', sourcePath: '', format: '' }; devices = ''; poolOpen = true; }}><Icon name="plus" size={14} /> Create pool</button>{/if}
		</div>
		{#if err}<div class="alert" style="margin:1rem">{err}</div>{/if}
		{#if loaded}
			<DataTable rows={pools} columns={poolCols} key={(p) => p.name} caption="Storage pools" empty="No storage pools. Create one to store VM disks.">
				{#snippet cell(p, c)}
					{#if c.key === 'name'}
						<button class="linkish" class:sel={p.name === selected} disabled={!p.active} onclick={() => (selected = p.name)}>{p.name}</button>
						{#if p.autostart}<span class="badge">autostart</span>{/if}
					{:else if c.key === 'type'}{p.type}
					{:else if c.key === 'path'}<span class="mono">{p.path}</span>{#if p.source}<div class="muted small mono">{p.source}</div>{/if}
					{:else if c.key === 'usage'}{#if p.active && p.capacity}<Meter value={(p.allocation / p.capacity) * 100} label="{bytes(p.allocation)} of {bytes(p.capacity)} used{onFilesystem(p.type) ? ' on its filesystem, other files on it included' : ''}" />{:else}–{/if}
					{:else if c.key === 'free'}{#if p.active}{bytes(p.available)} <span class="muted small">of {bytes(p.capacity)}</span>{:else}–{/if}
					{:else if c.key === 'state'}<StatusBadge status={p.active ? 'running' : 'shutoff'} label={p.active ? 'Active' : 'Inactive'} />
					{:else if c.key === 'actions' && admin}
						<div class="toolbar">
							{#if p.active}
								<button class="btn sm" onclick={() => act(p, 'refresh', `Refreshed ${p.name}`)}><Icon name="refresh" size={14} /> Refresh</button>
								<button class="btn sm" onclick={() => act(p, 'stop', `Stopped ${p.name}`)}><Icon name="stop" size={14} /> Stop</button>
							{:else}
								<button class="btn sm" onclick={() => act(p, 'start', `Started ${p.name}`)}><Icon name="play" size={14} /> Start</button>
							{/if}
							<button class="btn sm" onclick={() => act(p, p.autostart ? 'noautostart' : 'autostart', `Autostart ${p.autostart ? 'off' : 'on'}`)}>{p.autostart ? 'Disable' : 'Enable'} autostart</button>
							<button class="btn sm danger" disabled={p.active} title={p.active ? 'Stop the pool first' : 'Delete'} onclick={() => { delPool = p; delPoolOpen = true; }}><Icon name="trash" size={14} /></button>
						</div>
					{/if}
				{/snippet}
			</DataTable>
		{:else}
			<div class="empty">Loading…</div>
		{/if}
	</div>

	{#if sel}
		<div class="card">
			<div class="card-header">
				<h2 class="card-title">Volumes in {sel.name}</h2>
				<span class="spacer"></span>
				{#if operator}<button class="btn sm primary" onclick={() => { vName = ''; vSize = 20; vFormat = 'qcow2'; volOpen = true; }}><Icon name="plus" size={14} /> Create volume</button>{/if}
			</div>
			{#if sel.active && operator}
				<div class="import-row">
					<ImageImport nodeId={node.id} pool={sel.name} onimported={async () => { await loadVolumes(); await load(); }} />
				</div>
			{/if}
			{#if volErr}<div class="alert" style="margin:1rem">{volErr}</div>{/if}
			<DataTable rows={volumes} columns={volCols} key={(v) => v.path} search={(v) => `${v.name} ${v.usedBy.join(' ')}`} caption="Volumes" empty="This pool is empty.">
				{#snippet cell(v, c)}
					{#if c.key === 'name'}<strong>{v.name}</strong><div class="muted small mono">{v.path}</div>
					{:else if c.key === 'format'}{v.format || v.type}
					{:else if c.key === 'size'}{bytes(v.capacity)}
					{:else if c.key === 'alloc'}{bytes(v.allocation)}
					{:else if c.key === 'used'}
						{#each v.usedBy as u (u)}<a href="/nodes/{encodeURIComponent(node.id)}/vms/{encodeURIComponent(u)}?tab=disks">{u}</a> {:else}<span class="muted">–</span>{/each}
					{:else if c.key === 'actions' && operator}
						<button class="btn sm danger" disabled={v.usedBy.length > 0} title={v.usedBy.length ? 'In use' : 'Delete'} onclick={() => { delVol = v; delVolOpen = true; }}><Icon name="trash" size={14} /> Delete</button>
					{/if}
				{/snippet}
			</DataTable>
		</div>
	{/if}
</div>

<Dialog bind:open={poolOpen} title="Create storage pool">
	<form id="poolform" onsubmit={(e) => { e.preventDefault(); createPool(); }}>
		<div class="form-grid">
			<label class="field"><span>Name</span><input class="input" bind:value={spec.name} required placeholder="vms" /></label>
			<label class="field">
				<span>Type</span>
				<select class="input" bind:value={spec.type}>
					<option value="dir">Directory</option>
					<option value="netfs">Network file system (NFS)</option>
					<option value="fs">Local block device (mount)</option>
					<option value="logical">LVM volume group</option>
				</select>
			</label>
		</div>
		{#if spec.type === 'netfs'}
			<div class="form-grid">
				<label class="field"><span>Server</span><input class="input" bind:value={spec.host} placeholder="nas.local" /></label>
				<label class="field"><span>Export</span><input class="input mono" bind:value={spec.sourcePath} placeholder="/export/vms" /></label>
				<label class="field">
					<span>NFS version</span>
					<select class="input" bind:value={spec.nfsVersion}>
						<option value="3">NFSv3 (recommended for VM disks)</option>
						<option value="4.1">NFSv4.1</option>
						<option value="">Negotiate (usually v4)</option>
					</select>
				</label>
			</div>
			<p class="hint">NFSv3 sends plain user ids, so libvirt can hand disks to the QEMU user on every node. Use the same mount point on all nodes so VMs can migrate.</p>
		{:else if spec.type === 'fs'}
			<label class="field"><span>Device</span><input class="input mono" bind:value={spec.sourcePath} placeholder="/dev/sdb1" /></label>
		{:else if spec.type === 'logical'}
			<div class="form-grid">
				<label class="field"><span>Volume group</span><input class="input" bind:value={spec.vgName} placeholder={spec.name || 'vg_vms'} /></label>
				<label class="field"><span>Physical volumes <small>(only to create a new VG)</small></span><input class="input mono" bind:value={devices} placeholder="/dev/sdb /dev/sdc" /></label>
			</div>
		{/if}
		{#if spec.type !== 'logical'}
			<label class="field"><span>{spec.type === 'dir' ? 'Directory' : 'Mount point'}</span><input class="input mono" bind:value={spec.path} placeholder="/var/lib/libvirt/images/vms" /></label>
		{/if}
		<label class="check"><input type="checkbox" bind:checked={spec.build} /> <span>{spec.type === 'logical' ? 'Create the volume group (erases the devices!)' : 'Create the directory if missing'}</span></label>
		<label class="check"><input type="checkbox" bind:checked={spec.autostart} /> <span>Start with the host</span></label>
	</form>
	{#snippet footer()}
		<button class="btn" onclick={() => (poolOpen = false)}>Cancel</button>
		<button class="btn primary" form="poolform" disabled={!spec.name}>Create</button>
	{/snippet}
</Dialog>

<Dialog bind:open={volOpen} title="Create volume in {selected}">
	<form id="volform" onsubmit={(e) => { e.preventDefault(); createVolume(); }}>
		<div class="form-grid">
			<label class="field"><span>Name</span><input class="input" bind:value={vName} required placeholder="data.qcow2" /></label>
			<label class="field"><span>Size (GiB)</span><input class="input" type="number" min="0.1" step="any" bind:value={vSize} /></label>
			<label class="field">
				<span>Format</span>
				<select class="input" bind:value={vFormat}>
					<option value="qcow2">qcow2</option>
					<option value="raw">raw</option>
				</select>
			</label>
		</div>
		{#if sel}<p class="hint">{bytes(sel.available)} free in {sel.name}.</p>{/if}
	</form>
	{#snippet footer()}
		<button class="btn" onclick={() => (volOpen = false)}>Cancel</button>
		<button class="btn primary" form="volform" disabled={!vName || vSize <= 0}>Create</button>
	{/snippet}
</Dialog>

<Dialog bind:open={delVolOpen} title="Delete {delVol?.name}?">
	<p style="margin:0">The file <span class="mono">{delVol?.path}</span> is deleted permanently.</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (delVolOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={async () => { delVolOpen = false; if (delVol) { await attempt(() => hostApi.deleteVolume(node.id, selected, delVol!.name), `Deleted ${delVol.name}`); await loadVolumes(); await load(); } }}>Delete</button>
	{/snippet}
</Dialog>

<Dialog bind:open={delPoolOpen} title="Delete pool {delPool?.name}?">
	<p style="margin:0">The pool definition is removed. Files in <span class="mono">{delPool?.path}</span> are kept.</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (delPoolOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={() => { delPoolOpen = false; if (delPool) act(delPool, 'delete', `Deleted ${delPool.name}`); }}>Delete</button>
	{/snippet}
</Dialog>

<style>
	.small {
		font-size: 0.75rem;
		overflow-wrap: anywhere;
	}
	.linkish {
		all: unset;
		cursor: pointer;
		font-weight: 600;
		color: var(--accent);
		margin-right: 0.3rem;
	}
	.linkish.sel {
		text-decoration: underline;
		text-underline-offset: 3px;
	}
	.linkish:disabled {
		color: var(--text-muted);
		cursor: default;
	}
	.linkish:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: 2px;
	}
	.import-row {
		padding: 0.75rem 1rem 0;
	}
</style>
