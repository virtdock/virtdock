<script lang="ts">
	import TimeChart, { type Series } from '../components/TimeChart.svelte';
	import { MAX_SERIES, slotFor } from '../metrics';
	import { live } from '../stores/live.svelte';
	import { timeRange } from '../stores/range.svelte';

	let { metric }: { metric: 'cpu' | 'mem' } = $props();

	const title = $derived(metric === 'cpu' ? 'CPU usage per node' : 'Memory usage per node');
	const shown = $derived(live.nodes.slice(0, MAX_SERIES));
	// Span the chosen window even before that much history exists, so
	// switching ranges shows right away (same as the node overview).
	const to = $derived(Math.max(0, ...shown.map((n) => live.history[n.id]?.at(-1)?.t ?? 0)) || Date.now());
	const from = $derived(to - timeRange.minutes * 60000);
	const series: Series[] = $derived(
		shown
			.filter((n) => (live.history[n.id]?.length ?? 0) > 0)
			.map((n) => ({
				id: n.id,
				label: n.name,
				slot: slotFor(live.nodes, n.id),
				points: (live.history[n.id] ?? []).filter((p) => p.t >= from).map((p) => ({ t: p.t, v: p[metric] }))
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
