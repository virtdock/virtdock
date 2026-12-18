<script lang="ts">
	import { api, type Hardware, type MetricPoint, type NodeSummary } from '../api';
	import RangePicker from '../components/RangePicker.svelte';
	import StatTile from '../components/StatTile.svelte';
	import TimeChart from '../components/TimeChart.svelte';
	import { bytes, duration, pct, rate } from '../format';
	import { RangeHistory } from '../stores/history.svelte';
	import { live } from '../stores/live.svelte';
	import { LIVE_MAX, timeRange } from '../stores/range.svelte';

	let { node }: { node: NodeSummary } = $props();
	const range = $derived(timeRange.minutes);

	// Hardware doesn't change while we look at it: fetch once per node.
	let hw = $state<Hardware | null>(null);
	$effect(() => {
		const id = node.id;
		const online = node.status === 'online';
		if (!online) return;
		api.hardware(id).then(
			(h) => {
				if (node.id === id) hw = h;
			},
			() => {}
		);
	});
	const cpuName = $derived(hw?.cpus[0]?.model);
	const system = $derived(hw ? [hw.system.vendor, hw.system.product, hw.system.version].filter(Boolean).join(' ') : '');

	// What the VMs have been given, against what the host has.
	const memTotal = $derived(node.latest?.memTotal ?? node.info?.memoryBytes ?? 0);
	const assignedPct = $derived(memTotal ? (node.domains.memAssigned / memTotal) * 100 : undefined);
	const threads = $derived(node.info?.cpus ?? 0);

	// Beyond the live hour: averages from the metric history.
	const nodeId = $derived(node.id);
	const longer = $derived(range > LIVE_MAX ? new RangeHistory((f, t) => api.metricsRange(nodeId, f, t), range, [] as MetricPoint[]) : null);
	$effect(() => longer?.start());

	// The chart always spans the selected window, even when less history
	// has been collected, so switching ranges is visible immediately.
	const liveHist = $derived(live.history[node.id] ?? []);
	const to = $derived(longer ? longer.to : (liveHist.at(-1)?.t ?? Date.now()));
	const from = $derived(to - range * 60000);
	const hist = $derived((longer ? longer.data : liveHist).filter((p) => p.t >= from));
	const s = (label: string, slot: number, f: (p: (typeof hist)[number]) => number, id = label) => ({
		id,
		label,
		slot,
		points: hist.map((p) => ({ t: p.t, v: f(p) }))
	});
	const l = $derived(node.latest);
	const info = $derived(node.info);
	// The tiles' trends are always the live samples.
	const recent = (f: (p: (typeof hist)[number]) => number) => liveHist.slice(-60).map(f);
</script>

<div class="grid">
	<div class="xs-6 lg-3">
		<StatTile label="CPU" icon="cpu" value={pct(l?.cpu)} sub="{info?.cpus ?? '–'} cores · {info?.mhz ?? '–'} MHz" trend={recent((p) => p.cpu)} trendMax={100} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Memory" icon="memory" value={bytes(l?.memUsed)} sub="of {bytes(l?.memTotal ?? info?.memoryBytes)} · {pct(l?.mem, 0)}" trend={recent((p) => p.mem)} trendMax={100} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Load average" icon="activity" value={node.load[0].toFixed(2)} sub="5m {node.load[1].toFixed(2)} · 15m {node.load[2].toFixed(2)}" trend={recent((p) => p.load1)} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Assigned to VMs" icon="vm" value={bytes(node.domains.memAssigned)}
			sub="{pct(assignedPct, 0)} of memory · {node.domains.vcpusAssigned} vCPUs on {threads} threads" />
	</div>

	<div class="range-row">
		<RangePicker />
		{#if longer?.error}<span class="muted vm-note">The metric history can't be read: {longer.error}</span>{/if}
		<span class="muted vm-note">
			Up {duration(node.uptime)} · {node.domains.running} of {node.domains.total} VMs running · all {node.domains.total} VMs would need {bytes(node.domains.memDefined)} and {node.domains.vcpusDefined} vCPUs
		</span>
	</div>

	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">CPU usage</h2></div>
		<div class="card-body">
			<TimeChart {from} {to} title="CPU usage" series={[s('CPU', 1, (p) => p.cpu)]} yMax={100} format={(v) => `${v.toFixed(0)}%`} />
		</div>
	</div>
	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">Memory usage</h2></div>
		<div class="card-body">
			<TimeChart {from} {to} title="Memory usage" series={[s('Memory', 2, (p) => p.mem)]} yMax={100} format={(v) => `${v.toFixed(0)}%`} />
		</div>
	</div>
	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">Network throughput</h2><span class="spacer"></span><span class="muted" style="font-size:.75rem">physical interfaces</span></div>
		<div class="card-body">
			<TimeChart {from} {to} title="Network throughput" series={[s('Receive', 3, (p) => p.netRx, 'rx'), s('Transmit', 4, (p) => p.netTx, 'tx')]} format={rate} area={false} />
		</div>
	</div>
	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">Host</h2></div>
		<dl class="info">
			<dt>Hostname</dt><dd>{info?.hostname ?? '–'}</dd>
			{#if system}<dt>System</dt><dd>{system}</dd>{/if}
			<dt>Address</dt><dd class="mono">{node.endpoint.user ? node.endpoint.user + '@' : ''}{node.endpoint.host ?? '–'}{node.endpoint.port && node.endpoint.port !== '22' ? ':' + node.endpoint.port : ''} <span class="badge">{node.endpoint.kind}</span></dd>
			<dt>CPU</dt><dd>{info ? `${cpuName ?? info.model}, ${info.sockets} socket · ${info.cores} cores · ${info.threads} threads` : '–'}</dd>
			<dt>Memory</dt><dd>{bytes(info?.memoryBytes)}</dd>
			<dt>Hypervisor</dt><dd>{info ? `${info.hypervisor} ${info.hypervisorVersion}` : '–'}</dd>
			<dt>libvirt</dt><dd>{info?.libvirtVersion ?? '–'}</dd>
			<dt>URI</dt><dd class="mono">{node.uri}</dd>
			{#if node.labels}
				<dt>Labels</dt>
				<dd>{#each Object.entries(node.labels) as [k, v] (k)}<span class="badge">{k}={v}</span> {/each}</dd>
			{/if}
		</dl>
	</div>
</div>

<style>
	.range-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem 1.25rem;
	}
	.vm-note {
		font-size: 0.8125rem;
	}
</style>
