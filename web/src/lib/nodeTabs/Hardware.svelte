<script lang="ts">
	import { api, type Hardware, type NodeSummary } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';

	let { node }: { node: NodeSummary } = $props();

	let hw = $state<Hardware | null>(null);
	let error = $state('');

	$effect(() => {
		const id = node.id;
		hw = null;
		error = '';
		api.hardware(id).then(
			(h) => {
				if (node.id === id) hw = h;
			},
			(e: Error) => {
				if (node.id === id) error = e.message;
			}
		);
	});

	type Mem = Hardware['memory'][number];
	type Pci = Hardware['pci'][number];

	const memCols: Column<Mem>[] = [
		{ key: 'slot', label: 'Slot', primary: true, sort: (m) => `${m.bank ?? ''} ${m.locator ?? ''}` },
		{ key: 'size', label: 'Size', sort: (m) => parseSize(m.size) },
		{ key: 'type', label: 'Type', sort: (m) => m.type ?? '' },
		{ key: 'speed', label: 'Speed', sort: (m) => parseInt(m.speed ?? '0') },
		{ key: 'module', label: 'Module', sort: (m) => `${m.manufacturer ?? ''} ${m.partNumber ?? ''}` }
	];
	const pciCols: Column<Pci>[] = [
		{ key: 'class', label: 'Class', sort: (p) => p.class },
		{ key: 'model', label: 'Model', primary: true, sort: (p) => p.product ?? '' },
		{ key: 'vendor', label: 'Vendor', sort: (p) => p.vendor ?? '' },
		{ key: 'driver', label: 'Driver', sort: (p) => p.driver ?? '' },
		{ key: 'address', label: 'Slot', sort: (p) => p.address }
	];

	// "16 GB" / "8 GiB" / "512 MB" → bytes, for sorting.
	function parseSize(s: string): number {
		const m = /([\d.]+)\s*([KMGT])/i.exec(s);
		if (!m) return 0;
		return parseFloat(m[1]) * 1024 ** ' KMGT'.indexOf(m[2].toUpperCase());
	}
	const join = (...parts: (string | undefined)[]) => parts.filter(Boolean).join(' ');
	const totalMem = $derived(hw ? hw.memory.reduce((a, m) => a + parseSize(m.size), 0) : 0);
</script>

{#if error}
	<div class="alert">Couldn't read the hardware: {error}</div>
{:else if !hw}
	<div class="card"><div class="empty">Loading…</div></div>
{:else}
	{#each hw.notes as n (n)}<div class="alert info note">{n}</div>{/each}
	<div class="grid">
		<div class="card lg-6">
			<div class="card-header"><h2 class="card-title">System</h2></div>
			<dl class="info">
				<dt>Model</dt><dd>{join(hw.system.vendor, hw.system.product) || '–'}</dd>
				{#if hw.system.version}<dt>Version</dt><dd>{hw.system.version}</dd>{/if}
				{#if hw.board.product}<dt>Mainboard</dt><dd>{join(hw.board.vendor, hw.board.product, hw.board.version)}</dd>{/if}
				<dt>BIOS</dt><dd>{join(hw.bios.vendor, hw.bios.version) || '–'}{hw.bios.date ? ` (${hw.bios.date})` : ''}</dd>
			</dl>
		</div>
		<div class="card lg-6">
			<div class="card-header"><h2 class="card-title">Processor</h2></div>
			<dl class="info">
				{#each hw.cpus as c, i (i)}
					<dt>{c.socket || `CPU ${i}`}</dt>
					<dd>{c.model || join(c.vendor, c.family) || '–'}{c.maxMhz ? ` · up to ${(c.maxMhz / 1000).toFixed(1)} GHz` : ''}</dd>
				{:else}
					<dt>CPU</dt><dd>{node.info?.model ?? '–'}</dd>
				{/each}
				{#if node.info}<dt>Threads</dt><dd>{node.info.sockets} socket · {node.info.cores} cores · {node.info.cpus} threads</dd>{/if}
			</dl>
		</div>

		<div class="card">
			<div class="card-header">
				<h2 class="card-title">Memory</h2>
				<span class="spacer"></span>
				{#if hw.memory.length}<span class="muted" style="font-size:.75rem">{hw.memory.length} modules · {(totalMem / 1024 ** 3).toFixed(0)} GiB</span>{/if}
			</div>
			<DataTable rows={hw.memory} columns={memCols} key={(m) => `${m.bank}/${m.locator}`} caption="Memory modules" empty="The firmware doesn't list memory modules.">
				{#snippet cell(m, c)}
					{#if c.key === 'slot'}{join(m.bank, m.locator) || '–'}
					{:else if c.key === 'size'}{m.size}
					{:else if c.key === 'type'}{join(m.type, m.formFactor) || '–'}
					{:else if c.key === 'speed'}{m.speed ?? '–'}
					{:else if c.key === 'module'}{join(m.manufacturer, m.partNumber) || '–'}
					{/if}
				{/snippet}
			</DataTable>
		</div>

		<div class="card">
			<div class="card-header">
				<h2 class="card-title">PCI devices</h2>
				<span class="spacer"></span>
				<span class="muted" style="font-size:.75rem">{hw.pci.length} devices</span>
			</div>
			<DataTable rows={hw.pci} columns={pciCols} key={(p) => p.address} caption="PCI devices" search={(p) => `${p.class} ${p.product} ${p.vendor} ${p.driver} ${p.address}`} empty="No PCI devices reported.">
				{#snippet cell(p, c)}
					{#if c.key === 'class'}{p.class}
					{:else if c.key === 'model'}{p.product ?? '–'}
					{:else if c.key === 'vendor'}{p.vendor ?? '–'}
					{:else if c.key === 'driver'}{#if p.driver}<span class="mono">{p.driver}</span>{:else}<span class="muted">none</span>{/if}
					{:else if c.key === 'address'}<span class="mono">{p.address}</span>
					{/if}
				{/snippet}
			</DataTable>
		</div>
	</div>
{/if}

<style>
	.note {
		margin-bottom: 1rem;
	}
</style>
