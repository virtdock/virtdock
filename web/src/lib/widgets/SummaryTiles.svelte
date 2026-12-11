<script lang="ts">
	import StatTile from '../components/StatTile.svelte';
	import { bytes, pct } from '../format';
	import { aggregate } from '../metrics';
	import { live } from '../stores/live.svelte';

	const online = $derived(live.nodes.filter((n) => n.status === 'online'));
	const vms = $derived(online.reduce((a, n) => ({ r: a.r + n.domains.running, t: a.t + n.domains.total }), { r: 0, t: 0 }));
	const cores = $derived(online.reduce((a, n) => a + (n.info?.cpus ?? 0), 0));
	const cpu = $derived.by(() => {
		const w = online.reduce((a, n) => a + (n.info?.cpus ?? 1), 0);
		return w ? online.reduce((a, n) => a + (n.latest?.cpu ?? 0) * (n.info?.cpus ?? 1), 0) / w : undefined;
	});
	const memUsed = $derived(online.reduce((a, n) => a + (n.latest?.memUsed ?? 0), 0));
	const memTotal = $derived(online.reduce((a, n) => a + (n.latest?.memTotal ?? n.info?.memoryBytes ?? 0), 0));
	const memAssigned = $derived(online.reduce((a, n) => a + (n.domains.memAssigned ?? 0), 0));

	const last = (arr: { v: number }[], n = 60) => arr.slice(-n).map((p) => p.v);
	const cpuTrend = $derived(last(aggregate(live.history, online, (p) => p.cpu)));
	const memTrend = $derived(last(aggregate(live.history, online, (p) => p.memUsed, 'sum')));
	const vmTrend = $derived(last(aggregate(live.history, online, (p) => p.vms, 'sum')));
</script>

<div class="grid tiles">
	<div class="xs-6 lg-3">
		<StatTile label="Nodes online" icon="server" value="{online.length} / {live.nodes.length}"
			sub={live.nodes.length - online.length ? `${live.nodes.length - online.length} unreachable` : 'All nodes reachable'} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Running VMs" icon="vm" value={String(vms.r)} sub="{vms.t} defined" trend={vmTrend} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="CPU (all nodes)" icon="cpu" value={pct(cpu)} sub="{cores} cores" trend={cpuTrend} trendMax={100} />
	</div>
	<div class="xs-6 lg-3">
		<StatTile label="Memory used" icon="memory" value={bytes(memUsed)} sub="of {bytes(memTotal)} ({pct(memTotal ? (memUsed / memTotal) * 100 : undefined, 0)}) · {bytes(memAssigned)} assigned to VMs" trend={memTrend} trendMax={memTotal || undefined} />
	</div>
</div>
