<script lang="ts">
	import { hostApi, vmApi, type DiskSpec, type Pool, type VMDisk } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Dialog from '../components/Dialog.svelte';
	import Icon from '../components/Icon.svelte';
	import Meter from '../components/Meter.svelte';
	import VolumePicker from '../components/VolumePicker.svelte';
	import { bytes } from '../format';
	import { change, GiB, isRunning, type VMProps } from './util';
	import { session } from '../stores/session.svelte';
	const operator = $derived(session.can('operator'));

	let { node, vm, reload }: VMProps = $props();

	const columns: Column<VMDisk>[] = [
		{ key: 'target', label: 'Device', primary: true, sort: (d) => d.target },
		{ key: 'source', label: 'Source', sort: (d) => d.source },
		{ key: 'bus', label: 'Bus' },
		{ key: 'size', label: 'Size', align: 'right', sort: (d) => d.capacity ?? 0 },
		{ key: 'used', label: 'Allocated' },
		{ key: 'actions', label: 'Actions', actions: true }
	];

	// Show the running disks plus changes waiting for a restart: disks only
	// in the saved configuration (not hot-pluggable) and disks going away.
	type Row = VMDisk & { pending?: 'add' | 'remove' };
	const rows = $derived.by<Row[]>(() => {
		const next = vm.next?.disks;
		if (!next) return vm.disks;
		const live: Row[] = vm.disks.map((d) => {
			const n = next.find((x) => x.target === d.target);
			return n ? { ...d, bootOrder: n.bootOrder } : { ...d, pending: 'remove' };
		});
		return [...live, ...next.filter((n) => !vm.disks.some((d) => d.target === n.target)).map((d) => ({ ...d, pending: 'add' as const }))];
	});

	// ---- add ----
	let addOpen = $state(false);
	let pools = $state<Pool[]>([]);
	let spec = $state<DiskSpec>({ mode: 'new', pool: '', sizeBytes: 20 * GiB, format: 'qcow2', bus: 'virtio' });
	let sizeGiB = $state(20);
	let busy = $state(false);
	// The dialog's choice; "usb" is an existing image on a removable USB disk.
	let kind = $state<'new' | 'existing' | 'usb' | 'cdrom'>('new');
	const kinds = [
		{ id: 'new', label: 'New volume' },
		{ id: 'existing', label: 'Existing image' },
		{ id: 'usb', label: 'USB drive' },
		{ id: 'cdrom', label: 'CD/DVD drive' }
	] as const;
	async function openAdd() {
		pools = ((await hostApi.pools(node.id).catch(() => [])) as Pool[]).filter((p) => p.active);
		spec = { mode: 'new', pool: pools.find((p) => p.name === 'default')?.name ?? pools[0]?.name ?? '', format: 'qcow2', bus: 'virtio', path: '', cache: '' };
		sizeGiB = 20;
		kind = 'new';
		addOpen = true;
	}
	async function add() {
		busy = true;
		const s: DiskSpec = { ...spec, sizeBytes: Math.round(sizeGiB * GiB) };
		s.mode = kind === 'usb' ? 'existing' : kind;
		if (kind === 'usb') Object.assign(s, { bus: 'usb', removable: true });
		if (kind === 'cdrom') s.bus = '';
		if (kind === 'new') s.bootFirst = false;
		// The server takes an existing image's format from libvirt.
		else s.format = '';
		const ok = await change(() => vmApi.addDisk(node.id, vm.name, s), 'Disk added', reload);
		busy = false;
		if (ok) addOpen = false;
	}

	// ---- media ----
	let mediaOpen = $state(false);
	let mediaDisk = $state<VMDisk | null>(null);
	let mediaPath = $state('');
	let mediaBoot = $state(false);
	function openMedia(d: VMDisk) {
		mediaDisk = d;
		mediaPath = '';
		mediaBoot = false;
		mediaOpen = true;
	}
	async function insert() {
		if (!mediaDisk) return;
		const ok = await change(() => vmApi.media(node.id, vm.name, mediaDisk!.target, mediaPath, mediaBoot), 'Media inserted', reload);
		if (ok) mediaOpen = false;
	}

	// ---- remove ----
	let rmOpen = $state(false);
	let rmDisk = $state<VMDisk | null>(null);
	let rmStorage = $state(false);
	async function remove() {
		if (!rmDisk) return;
		rmOpen = false;
		await change(() => vmApi.removeDisk(node.id, vm.name, rmDisk!.target, rmStorage), `Removed ${rmDisk.target}`, reload);
	}
	const fill = (d: VMDisk) => (d.capacity ? ((d.allocation ?? 0) / d.capacity) * 100 : undefined);
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Disks</h2>
		<span class="spacer"></span>
		{#if operator}<button class="btn sm primary" onclick={openAdd}><Icon name="plus" size={14} /> Add disk</button>{/if}
	</div>
	<DataTable {rows} {columns} key={(d) => d.target} caption="Disks" empty="No disks.">
		{#snippet cell(d, c)}
			{#if c.key === 'target'}
				<span class="mono strong">{d.target}</span>
				<span class="badge">{d.device}</span>
				{#if d.readonly && d.device !== 'cdrom'}<span class="badge">read-only</span>{/if}
				{#if d.bootOrder === 1}<span class="badge">boots first</span>{/if}
				{#if d.pending === 'add'}<span class="badge info">added after restart</span>{/if}
				{#if d.pending === 'remove'}<span class="badge warn">removed after restart</span>{/if}
			{:else if c.key === 'source'}
				{#if d.source}<span class="mono src">{d.source}</span>{:else}<span class="muted">empty</span>{/if}
				{#if d.format}<span class="muted"> · {d.format}</span>{/if}
			{:else if c.key === 'bus'}
				{d.bus}{#if d.cache} <span class="muted">· cache {d.cache}</span>{/if}
			{:else if c.key === 'size'}
				{bytes(d.capacity, 1)}
			{:else if c.key === 'used'}
				{#if d.device === 'disk' && d.capacity}<Meter value={fill(d)} label="{bytes(d.allocation)} allocated" warnAt={101} />{:else}–{/if}
			{:else if c.key === 'actions' && operator}
				<div class="toolbar">
					{#if d.device === 'cdrom'}
						{#if d.source}
							<button class="btn sm" onclick={() => change(() => vmApi.media(node.id, vm.name, d.target, ''), 'Ejected', reload)}><Icon name="eject" size={14} /> Eject</button>
						{/if}
						<button class="btn sm" onclick={() => openMedia(d)}><Icon name="disk" size={14} /> {d.source ? 'Change' : 'Insert'}</button>
					{/if}
					<button class="btn sm danger" onclick={() => { rmDisk = d; rmStorage = false; rmOpen = true; }}><Icon name="trash" size={14} /> Remove</button>
				</div>
			{/if}
		{/snippet}
	</DataTable>
</div>
{#if isRunning(vm.state)}<p class="hint">Disks on virtio, SCSI and USB buses are hot-plugged into the running VM. SATA and IDE disks are added on the next start.</p>{/if}

<Dialog bind:open={addOpen} title="Add disk to {vm.name}">
	<div class="seg" role="radiogroup" aria-label="Disk type" style="margin-bottom:1rem">
		{#each kinds as k (k.id)}
			<button role="radio" aria-checked={kind === k.id} class:on={kind === k.id} onclick={() => (kind = k.id)}>{k.label}</button>
		{/each}
	</div>
	{#if kind === 'new'}
		<div class="form-grid">
			<label class="field">
				<span>Storage pool</span>
				<select class="input" bind:value={spec.pool}>
					{#each pools as p (p.name)}<option value={p.name}>{p.name} — {bytes(p.available, 0)} free</option>{/each}
				</select>
			</label>
			<label class="field">
				<span>Size (GiB)</span>
				<input class="input" type="number" min="1" step="1" bind:value={sizeGiB} />
			</label>
			<label class="field">
				<span>Format</span>
				<select class="input" bind:value={spec.format}>
					<option value="qcow2">qcow2 (thin, snapshots)</option>
					<option value="raw">raw (fastest)</option>
				</select>
			</label>
			<label class="field">
				<span>Name <small>(optional)</small></span>
				<input class="input" bind:value={spec.name} placeholder="{vm.name}-vdX.qcow2" />
			</label>
		</div>
	{:else if kind === 'existing'}
		<VolumePicker nodeId={node.id} bind:path={spec.path} />
	{:else if kind === 'usb'}
		<VolumePicker nodeId={node.id} bind:path={spec.path} label="USB image" filter={(v) => !/\.iso$/i.test(v.name)} />
		<p class="hint">Attached as a removable USB stick, like writing the image to a real stick with <code>dd</code> (e.g. installer <code>.img</code> or <code>.raw.xz</code> images).</p>
	{:else}
		<VolumePicker nodeId={node.id} bind:path={spec.path} label="ISO image" filter={(v) => /\.iso$/i.test(v.name)} />
		<p class="hint">Leave empty for an empty drive.</p>
	{/if}
	{#if kind !== 'new'}
		<label class="check"><input type="checkbox" bind:checked={spec.bootFirst} /> <span>Boot from this device first <small class="muted">— from the next start</small></span></label>
	{/if}
	{#if kind === 'new' || kind === 'existing'}
		<div class="form-grid">
			<label class="field">
				<span>Bus</span>
				<select class="input" bind:value={spec.bus}>
					<option value="virtio">virtio (best performance)</option>
					<option value="scsi">SCSI (virtio-scsi, supports discard)</option>
					<option value="sata">SATA (no guest drivers needed)</option>
					<option value="usb">USB</option>
				</select>
			</label>
			<label class="field">
				<span>Cache</span>
				<select class="input" bind:value={spec.cache}>
					<option value="">default</option>
					<option value="none">none (direct I/O)</option>
					<option value="writeback">writeback</option>
					<option value="writethrough">writethrough</option>
					<option value="unsafe">unsafe (fast, test only)</option>
				</select>
			</label>
		</div>
		<label class="check"><input type="checkbox" bind:checked={spec.readonly} /> <span>Read-only</span></label>
	{/if}
	{#snippet footer()}
		<button class="btn" onclick={() => (addOpen = false)}>Cancel</button>
		<button class="btn primary" disabled={busy || (kind === 'new' && !spec.pool) || ((kind === 'existing' || kind === 'usb') && !spec.path)} onclick={add}>Add</button>
	{/snippet}
</Dialog>

<Dialog bind:open={mediaOpen} title="Insert media into {mediaDisk?.target}">
	<VolumePicker nodeId={node.id} bind:path={mediaPath} label="ISO image" filter={(v) => /\.(iso|img)$/i.test(v.name)} />
	<label class="check"><input type="checkbox" bind:checked={mediaBoot} /> <span>Boot from this drive first <small class="muted">— from the next start</small></span></label>
	{#snippet footer()}
		<button class="btn" onclick={() => (mediaOpen = false)}>Cancel</button>
		<button class="btn primary" disabled={!mediaPath} onclick={insert}>Insert</button>
	{/snippet}
</Dialog>

<Dialog bind:open={rmOpen} title="Remove {rmDisk?.target} from {vm.name}?">
	<p style="margin-top:0">The disk is detached{isRunning(vm.state) ? ' from the running VM (the guest should not be using it)' : ''}.</p>
	{#if rmDisk?.device === 'disk' && rmDisk.source}
		<label class="check"><input type="checkbox" bind:checked={rmStorage} /> <span>Also delete the image <span class="mono">{rmDisk.source}</span></span></label>
	{/if}
	{#snippet footer()}
		<button class="btn" onclick={() => (rmOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={remove}>Remove</button>
	{/snippet}
</Dialog>

<style>
	.strong {
		font-weight: 600;
		margin-right: 0.3rem;
	}
	.src {
		overflow-wrap: anywhere;
	}
</style>
