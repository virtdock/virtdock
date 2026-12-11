<script lang="ts">
	import StatTile from '../components/StatTile.svelte';
	import Icon from '../components/Icon.svelte';
	import { bytes, pct, rate } from '../format';
	import { VMMetricsPoller } from './metrics.svelte';
	import { isRunning, osName, type VMProps } from './util';

	let { node, vm }: VMProps = $props();

	// Recreated only when the VM identity changes, not on every reload.
	const nodeId = $derived(node.id);
	const vmName = $derived(vm.name);
	const m = $derived(new VMMetricsPoller(nodeId, vmName, 120));
	$effect(() => m.start());

	const last = $derived(m.points.at(-1));
	const up = $derived(isRunning(vm.state));
	const recent = (f: (p: (typeof m.points)[number]) => number) => m.points.slice(-60).map(f);
	const diskTotal = $derived(vm.disks.filter((d) => d.device === 'disk').reduce((a, d) => a + (d.capacity ?? 0), 0));
	const ips = $derived(vm.interfaces.flatMap((i) => i.ips.filter((a) => !a.startsWith('fe80')).map((a) => ({ a, mac: i.mac }))));
	const memPct = $derived(last && last.memTotal ? (last.memUsed / last.memTotal) * 100 : undefined);
	const cfg = $derived(vm.next ?? vm);
	const tab = (t: string) => `?tab=${t}`;
</script>

<div class="grid">
	<div class="xs-6 lg-3">
		<StatTile label="CPU" icon="cpu" value={up ? pct(last?.cpu ?? vm.cpuPercent) : '–'} sub="{vm.vcpus} vCPU{vm.vcpus === 1 ? '' : 's'} · {vm.cpuMode === 'custom' ? vm.cpuModel : vm.cpuMode || 'default'}" trend={up ? recent((p) => p.cpu) : undefined} trendMax={100} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Memory" icon="memory" value={up && last?.memUsed ? bytes(last.memUsed) : bytes(vm.memoryBytes)} sub={up && memPct !== undefined ? `${pct(memPct, 0)} of ${bytes(vm.memoryBytes)}` : 'allocated'} trend={up ? recent((p) => (p.memTotal ? (p.memUsed / p.memTotal) * 100 : 0)) : undefined} trendMax={100} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Disk I/O" icon="disk" value={up ? rate((last?.diskRd ?? 0) + (last?.diskWr ?? 0)) : '–'} sub="{vm.disks.filter((d) => d.device === 'disk').length} disk{vm.disks.filter((d) => d.device === 'disk').length === 1 ? '' : 's'} · {bytes(diskTotal, 0)}" trend={up ? recent((p) => p.diskRd + p.diskWr) : undefined} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Network" icon="network" value={up ? rate((last?.netRx ?? 0) + (last?.netTx ?? 0)) : '–'} sub="{vm.interfaces.length} interface{vm.interfaces.length === 1 ? '' : 's'}" trend={up ? recent((p) => p.netRx + p.netTx) : undefined} />
	</div>

	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">System</h2><span class="spacer"></span><a class="btn sm ghost" href={tab('settings')}><Icon name="edit" size={14} /> Edit</a></div>
		<dl class="info">
			{#if vm.description}<dt>Description</dt><dd>{vm.description}</dd>{/if}
			<dt>Operating system</dt><dd>{vm.osName || osName(vm.osinfo) || 'unknown'}</dd>
			<dt>Hypervisor</dt><dd>{vm.type === 'kvm' ? 'KVM (hardware accelerated)' : vm.type === 'qemu' ? 'QEMU (emulated, slow)' : vm.type}</dd>
			<dt>Machine</dt><dd class="mono">{vm.arch} · {vm.machine}</dd>
			<dt>Firmware</dt>
			<dd>{vm.firmware === 'efi' ? 'UEFI' : 'BIOS'}{#if vm.secureBoot} · Secure Boot{/if}{#if vm.tpm} · TPM {vm.tpm}{/if}</dd>
			<dt>CPU</dt><dd>{cfg.vcpus} of max {cfg.maxVcpus} vCPUs · {cfg.cpuMode === 'custom' ? `model ${cfg.cpuModel}` : cfg.cpuMode || 'default model'}</dd>
			<dt>Memory</dt><dd>{bytes(cfg.memoryBytes)} (max {bytes(cfg.maxMemoryBytes)}){#if cfg.sharedMemory} · shared{/if}</dd>
			<dt>Boot order</dt><dd>{vm.bootOrder.length ? vm.bootOrder.join(' → ') : 'per device'}</dd>
			<dt>Guest agent</dt>
			<dd>
				{#if !vm.guestAgent}not configured{:else if vm.agentOnline}<Icon name="circle-check" size={14} /> connected{:else}configured, not connected{/if}
			</dd>
			<dt>UUID</dt><dd class="mono">{vm.uuid}</dd>
		</dl>
	</div>

	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">Network</h2><span class="spacer"></span><a class="btn sm ghost" href={tab('network')}>Manage</a></div>
		<dl class="info">
			<dt>IP addresses</dt>
			<dd>
				{#if ips.length}
					{#each ips as ip (ip.a)}<div class="mono">{ip.a}</div>{/each}
				{:else if up}<span class="muted">unknown — install the QEMU guest agent or use a libvirt network with DHCP</span>
				{:else}<span class="muted">VM is not running</span>{/if}
			</dd>
			{#each vm.interfaces as i (i.mac)}
				<dt>{i.model ?? 'nic'} <span class="mono muted">{i.mac}</span></dt>
				<dd>{i.type} <strong>{i.source}</strong>{#if i.linkState === 'down'} · <span class="badge">link down</span>{/if}</dd>
			{/each}
		</dl>
		<div class="card-header"><h2 class="card-title">Storage</h2><span class="spacer"></span><a class="btn sm ghost" href={tab('disks')}>Manage</a></div>
		<dl class="info">
			{#each vm.disks as d (d.target)}
				<dt class="mono">{d.target} <span class="muted">({d.bus})</span></dt>
				<dd>
					{#if d.device === 'cdrom'}<Icon name="eject" size={14} /> {d.source || 'empty'}
					{:else}<span class="mono">{d.source}</span> · {bytes(d.capacity, 0)}{/if}
				</dd>
			{/each}
		</dl>
		<div class="card-header"><h2 class="card-title">Console</h2><span class="spacer"></span><a class="btn sm ghost" href={tab('console')}>Open</a></div>
		<dl class="info">
			<dt>Graphics</dt>
			<dd>{vm.graphics.map((g) => `${g.type.toUpperCase()}${g.port > 0 ? ' :' + g.port : ''}`).join(', ') || 'none'}{#if vm.video} · video {vm.video}{/if}</dd>
			<dt>Serial console</dt><dd>{vm.serial ? 'available' : 'none'}</dd>
			<dt>Snapshots</dt><dd><a href={tab('snapshots')}>{vm.snapshots}</a></dd>
			<dt>Node</dt><dd><a href="/nodes/{encodeURIComponent(node.id)}">{node.name}</a></dd>
		</dl>
	</div>
</div>
