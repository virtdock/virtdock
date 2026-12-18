<script lang="ts">
	import { api, type MetricPoint } from '../api';
	import TimeChart, { type Series } from '../components/TimeChart.svelte';
	import { MAX_SERIES, slotFor } from '../metrics';
	import { RangeHistory, sharedRange } from '../stores/history.svelte';
	import { live } from '../stores/live.svelte';
	import { LIVE_MAX, timeRange } from '../stores/range.svelte';

	let { metric }: { metric: 'cpu' | 'mem' } = $props();

	const title = $derived(metric === 'cpu' ? 'CPU usage per node' : 'Memory usage per node');
	const shown = $derived(live.nodes.slice(0, MAX_SERIES));
	const range = $derived(timeRange.minutes);

	// Beyond the live hour: every shown node's averages from the metric
	// history, fetched once for both dashboard charts. A node whose history
	// can't be read is left out rather than failing the chart.
	const ids = $derived(shown.map((n) => n.id).join(','));
	const longer = $derived(
		range > LIVE_MAX
			? sharedRange(
					`cluster|${range}|${ids}`,
					() =>
						new RangeHistory(
							async (f, t) =>
								Object.fromEntries(
									await Promise.all(ids.split(',').map(async (id) => [id, await api.metricsRange(id, f, t, 300).catch(() => [])] as const))
								) as Record<string, MetricPoint[]>,
							range,
							{} as Record<string, MetricPoint[]>
						)
				)
			: null
	);
	$effect(() => longer?.start());
	const pointsOf = (id: string) => (longer ? longer.data[id] : live.history[id]) ?? [];

	// Span the chosen window even before that much history exists, so
	// switching ranges shows right away (same as the node overview).
	const to = $derived(longer ? longer.to : Math.max(0, ...shown.map((n) => live.history[n.id]?.at(-1)?.t ?? 0)) || Date.now());
	const from = $derived(to - range * 60000);
	const series: Series[] = $derived(
		shown
			.filter((n) => pointsOf(n.id).length > 0)
			.map((n) => ({
				id: n.id,
				label: n.name,
				slot: slotFor(live.nodes, n.id),
				points: pointsOf(n.id)
					.filter((p) => p.t >= from)
					.map((p) => ({ t: p.t, v: p[metric] }))
			}))
	);
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">{title}</h2>
		<span class="spacer"></span>
		<span class="muted" style="font-size:.75rem">%</span>
	</div>
	<div class="card-body">
		<TimeChart {from} {to} {title} {series} yMax={100} format={(v) => `${v.toFixed(0)}%`} height={220} />
		{#if live.nodes.length > MAX_SERIES}
			<p class="muted" style="margin:.5rem 0 0;font-size:.75rem">Showing {MAX_SERIES} of {live.nodes.length} nodes.</p>
		{/if}
	</div>
</div>
