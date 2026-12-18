<script lang="ts">
	import { vmApi, type VMPoint } from '../api';
	import RangePicker from '../components/RangePicker.svelte';
	import TimeChart from '../components/TimeChart.svelte';
	import { bytes, rate } from '../format';
	import { RangeHistory } from '../stores/history.svelte';
	import { LIVE_MAX } from '../stores/range.svelte';
	import { VMMetricsPoller } from './metrics.svelte';
	import { isRunning, type VMProps } from './util';

	let { node, vm }: VMProps = $props();

	// Recreated only when the VM identity changes, not on every reload.
	const nodeId = $derived(node.id);
	const vmName = $derived(vm.name);
	const m = $derived(new VMMetricsPoller(nodeId, vmName));
	$effect(() => m.start());

	let range = $state(15);
	// Beyond the live hour: averages from the metric history.
	const longer = $derived(range > LIVE_MAX ? new RangeHistory((f, t) => vmApi.metricsRange(nodeId, vmName, f, t), range, [] as VMPoint[]) : null);
	$effect(() => longer?.start());
	const to = $derived(longer ? longer.to : (m.points.at(-1)?.t ?? Date.now()));
	const from = $derived(to - range * 60000);
	const hist = $derived((longer ? longer.data : m.points).filter((p) => p.t >= from));
	type P = (typeof hist)[number];
	const s = (label: string, slot: number, f: (p: P) => number, id = label) => ({
		id,
		label,
		slot,
		points: hist.map((p) => ({ t: p.t, v: f(p) }))
	});
</script>

<div class="grid">
	<div class="range-row">
		<RangePicker bind:value={range} />
		{#if longer?.error}<span class="muted">The metric history can't be read: {longer.error}</span>{/if}
		{#if !isRunning(vm.state)}<span class="muted">The VM is not running; no new samples are collected.</span>{/if}
	</div>

	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">CPU usage</h2><span class="spacer"></span><span class="muted" style="font-size:.75rem">100% = all {vm.vcpus} vCPUs busy</span></div>
		<div class="card-body">
			<TimeChart {from} {to} title="CPU usage" series={[s('CPU', 1, (p) => p.cpu)]} yMax={100} format={(v) => `${v.toFixed(0)}%`} />
		</div>
	</div>
	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">Memory used</h2><span class="spacer"></span><span class="muted" style="font-size:.75rem">of {bytes(vm.memoryBytes)}</span></div>
		<div class="card-body">
			<TimeChart {from} {to} title="Memory used" series={[s('Memory', 2, (p) => p.memUsed)]} yMax={vm.memoryBytes} format={(v) => bytes(v, 0)} />
		</div>
	</div>
	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">Disk throughput</h2></div>
		<div class="card-body">
			<TimeChart {from} {to} title="Disk throughput" series={[s('Read', 3, (p) => p.diskRd, 'rd'), s('Write', 4, (p) => p.diskWr, 'wr')]} format={rate} area={false} />
		</div>
	</div>
	<div class="card lg-6">
		<div class="card-header"><h2 class="card-title">Network throughput</h2></div>
		<div class="card-body">
			<TimeChart {from} {to} title="Network throughput" series={[s('Receive', 5, (p) => p.netRx, 'rx'), s('Transmit', 6, (p) => p.netTx, 'tx')]} format={rate} area={false} />
		</div>
	</div>
</div>

<style>
	.range-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.5rem 1.25rem;
	}
</style>
