<script lang="ts">
	import type { NodeSummary } from '../api';
	import StatTile from '../components/StatTile.svelte';
	import TimeChart from '../components/TimeChart.svelte';
	import { bytes, duration, pct, rate } from '../format';
	import { live } from '../stores/live.svelte';

	let { node }: { node: NodeSummary } = $props();

	const ranges = [
		{ id: 5, label: '5m' },
		{ id: 15, label: '15m' },
		{ id: 60, label: '1h' }
	];
	let range = $state(15);

	// The chart always spans the selected window, even when less history
	// has been collected, so switching ranges is visible immediately.
	const to = $derived((live.history[node.id] ?? []).at(-1)?.t ?? Date.now());
	const from = $derived(to - range * 60000);
	const hist = $derived((live.history[node.id] ?? []).filter((p) => p.t >= from));
	const s = (label: string, slot: number, f: (p: (typeof hist)[number]) => number, id = label) => ({
		id,
		label,
		slot,
		points: hist.map((p) => ({ t: p.t, v: f(p) }))
	});
	const l = $derived(node.latest);
	const info = $derived(node.info);
	const recent = (f: (p: (typeof hist)[number]) => number) => hist.slice(-60).map(f);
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
		<StatTile label="Uptime" icon="clock" value={duration(node.uptime)} sub="{node.domains.running} of {node.domains.total} VMs running" />
	</div>

	<div class="filters">
		<span class="muted">Time range</span>
		<div class="seg" role="radiogroup" aria-label="Time range">
			{#each ranges as r (r.id)}
				<button role="radio" aria-checked={range === r.id} class:on={range === r.id} onclick={() => (range = r.id)}>{r.label}</button>
			{/each}
		</div>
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
			<dt>Address</dt><dd class="mono">{node.endpoint.user ? node.endpoint.user + '@' : ''}{node.endpoint.host ?? '–'}{node.endpoint.port && node.endpoint.port !== '22' ? ':' + node.endpoint.port : ''} <span class="badge">{node.endpoint.kind}</span></dd>
			<dt>CPU</dt><dd>{info ? `${info.model}, ${info.sockets} socket · ${info.cores} cores · ${info.threads} threads` : '–'}</dd>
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
