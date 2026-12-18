<script lang="ts" module>
	export interface Series {
		id: string;
		label: string;
		/** Categorical slot 1..8. Must follow the entity (e.g. node), never its rank. */
		slot: number;
		points: { t: number; v: number }[];
	}
</script>

<script lang="ts">
	import { axisTime, pointTime } from '../format';

	let {
		series,
		height = 200,
		yMax,
		format = (v: number) => v.toFixed(1),
		area = series.length === 1,
		title,
		from,
		to
	}: {
		series: Series[];
		height?: number;
		/** Fixed top of the y axis (e.g. 100 for percentages); auto when omitted. */
		yMax?: number;
		format?: (v: number) => string;
		area?: boolean;
		/** Accessible name of the chart. */
		title: string;
		/** Explicit time window (unix ms). Defaults to the data's extent. */
		from?: number;
		to?: number;
	} = $props();

	let width = $state(0);
	const pad = { l: 46, r: 10, t: 10, b: 22 };
	const uid = Math.random().toString(36).slice(2, 8);

	const plotW = $derived(Math.max(0, width - pad.l - pad.r));
	const plotH = $derived(height - pad.t - pad.b);

	const all = $derived(series.flatMap((s) => s.points));
	const tMin = $derived(from ?? (all.length ? Math.min(...all.map((p) => p.t)) : 0));
	const tMax = $derived(to ?? (all.length ? Math.max(...all.map((p) => p.t)) : 1));

	function niceMax(v: number) {
		if (v <= 0) return 1;
		const e = Math.pow(10, Math.floor(Math.log10(v)));
		for (const m of [1, 2, 2.5, 5, 10]) if (m * e >= v) return m * e;
		return 10 * e;
	}
	const top = $derived(yMax ?? niceMax(Math.max(0, ...all.map((p) => p.v)) * 1.1));

	const x = (t: number) => pad.l + (tMax === tMin ? plotW : ((t - tMin) / (tMax - tMin)) * plotW);
	const y = (v: number) => pad.t + plotH - (Math.min(v, top) / top) * plotH;

	const yTicks = $derived([0, 0.25, 0.5, 0.75, 1].map((f) => f * top));
	const xTicks = $derived.by(() => {
		const n = Math.max(2, Math.floor(plotW / (tMax - tMin < 10 * 60000 ? 110 : 90)));
		if (!all.length || tMax === tMin) return [];
		return Array.from({ length: n }, (_, i) => tMin + ((tMax - tMin) * (i + 0.5)) / n);
	});

	/** Splits points where samples are missing (node offline). A gap is
	 * three times the spacing of the stretch being drawn, so minute
	 * averages from the history followed by live samples every few
	 * seconds both draw as lines. */
	function segments(points: { t: number; v: number }[]) {
		const dts = points.slice(1).map((p, i) => p.t - points[i].t).sort((a, b) => a - b);
		const median = dts[Math.floor(dts.length / 2)] ?? 5000;
		const out: { t: number; v: number }[][] = [];
		let step = median;
		points.forEach((p, i) => {
			const dt = i === 0 ? 0 : p.t - points[i - 1].t;
			const gap = i === 0 || dt > 3 * Math.max(median, step);
			step = gap ? median : dt;
			if (gap) out.push([p]);
			else out[out.length - 1].push(p);
		});
		return out;
	}
	const line = (seg: { t: number; v: number }[]) =>
		seg.map((p, i) => `${i === 0 ? 'M' : 'L'}${x(p.t).toFixed(1)},${y(p.v).toFixed(1)}`).join('');
	function path(points: { t: number; v: number }[]) {
		return segments(points).map(line).join('');
	}
	/** The area under each unbroken stretch, not across the gaps. */
	function areaPath(points: { t: number; v: number }[]) {
		const base = y(0).toFixed(1);
		return segments(points)
			.filter((seg) => seg.length > 1)
			.map((seg) => `${line(seg)}L${x(seg[seg.length - 1].t).toFixed(1)},${base}L${x(seg[0].t).toFixed(1)},${base}Z`)
			.join('');
	}

	// ---- hover / touch scrubbing ----
	let hoverT = $state<number | null>(null);
	let svgEl = $state<SVGSVGElement>();

	function nearest(points: { t: number; v: number }[], t: number) {
		let lo = 0,
			hi = points.length - 1;
		if (hi < 0) return undefined;
		while (lo < hi) {
			const mid = (lo + hi) >> 1;
			if (points[mid].t < t) lo = mid + 1;
			else hi = mid;
		}
		const a = points[Math.max(0, lo - 1)],
			b = points[lo];
		return Math.abs(a.t - t) <= Math.abs(b.t - t) ? a : b;
	}

	function onPointer(e: PointerEvent) {
		if (!svgEl || !all.length) return;
		const r = svgEl.getBoundingClientRect();
		const px = Math.min(Math.max(e.clientX - r.left, pad.l), pad.l + plotW);
		const t = tMin + ((px - pad.l) / Math.max(1, plotW)) * (tMax - tMin);
		// Snap to the nearest real sample of the longest series.
		const ref = [...series].sort((a, b) => b.points.length - a.points.length)[0];
		hoverT = nearest(ref.points, t)?.t ?? t;
	}

	const hover = $derived.by(() => {
		if (hoverT === null) return null;
		const rows = series
			.map((s) => ({ s, p: nearest(s.points, hoverT!) }))
			// Within one sample step: 30s live, a bucket's width for history.
			.filter((r) => r.p && Math.abs(r.p.t - hoverT!) < Math.max(30000, (tMax - tMin) / 100))
			.sort((a, b) => b.p!.v - a.p!.v);
		return { t: hoverT, rows };
	});

	const latest = (s: Series) => s.points[s.points.length - 1]?.v;
	const tableRows = $derived.by(() => {
		const ref = [...series].sort((a, b) => b.points.length - a.points.length)[0];
		return ref ? ref.points.slice(-12).map((p) => p.t) : [];
	});
</script>

<figure class="chart" aria-label={title}>
	{#if series.length > 1}
		<!-- Legend doubles as direct labels with live values. -->
		<ul class="legend">
			{#each series as s (s.id)}
				<li>
					<span class="swatch" style="background: var(--series-{s.slot})"></span>
					<span class="name">{s.label}</span>
					<span class="val">{latest(s) !== undefined ? format(latest(s)!) : '–'}</span>
				</li>
			{/each}
		</ul>
	{/if}

	<div class="plot" bind:clientWidth={width} style="height:{height}px">
		{#if !all.length}
			<div class="empty-chart">Collecting data…</div>
		{:else if width > 0}
			<svg
				bind:this={svgEl}
				{width}
				{height}
				role="img"
				aria-hidden="true"
				onpointermove={onPointer}
				onpointerdown={onPointer}
				onpointerleave={() => (hoverT = null)}
				onpointercancel={() => (hoverT = null)}
			>
				<defs>
					{#each series as s (s.id)}
						<linearGradient id="g-{uid}-{s.id}" x1="0" x2="0" y1="0" y2="1">
							<stop offset="0%" stop-color="var(--series-{s.slot})" stop-opacity="0.28" />
							<stop offset="100%" stop-color="var(--series-{s.slot})" stop-opacity="0" />
						</linearGradient>
					{/each}
				</defs>

				{#each yTicks as v, i (i)}
					<line class={i === 0 ? 'baseline' : 'grid'} x1={pad.l} x2={pad.l + plotW} y1={y(v)} y2={y(v)} />
					<text class="tick" x={pad.l - 6} y={y(v)} text-anchor="end" dominant-baseline="middle">{format(v)}</text>
				{/each}
				{#each xTicks as t (t)}
					<text class="tick" x={x(t)} y={height - 6} text-anchor="middle">{axisTime(t, tMax - tMin)}</text>
				{/each}

				{#each series as s (s.id)}
					{#if area}
						<path d={areaPath(s.points)} fill="url(#g-{uid}-{s.id})" />
					{/if}
					<path class="line" d={path(s.points)} stroke="var(--series-{s.slot})" />
				{/each}

				{#if hover}
					<line class="crosshair" x1={x(hover.t)} x2={x(hover.t)} y1={pad.t} y2={pad.t + plotH} />
					{#each hover.rows as r (r.s.id)}
						<circle class="dot" cx={x(r.p!.t)} cy={y(r.p!.v)} r="4" fill="var(--series-{r.s.slot})" />
					{/each}
				{/if}
			</svg>

			{#if hover && hover.rows.length}
				{@const left = x(hover.t)}
				<div class="tooltip" class:flip={left > width * 0.6} style="left:{left}px">
					<div class="tt-time">{pointTime(hover.t, tMax - tMin)}</div>
					{#each hover.rows as r (r.s.id)}
						<div class="tt-row">
							<span class="swatch" style="background: var(--series-{r.s.slot})"></span>
							<strong>{format(r.p!.v)}</strong>
							<span class="muted">{r.s.label}</span>
						</div>
					{/each}
				</div>
			{/if}
		{/if}
	</div>

	<table class="sr-only">
		<caption>{title}, latest samples</caption>
		<thead>
			<tr>
				<th scope="col">Time</th>
				{#each series as s (s.id)}<th scope="col">{s.label}</th>{/each}
			</tr>
		</thead>
		<tbody>
			{#each tableRows as t (t)}
				<tr>
					<th scope="row">{pointTime(t, tMax - tMin)}</th>
					{#each series as s (s.id)}
						{@const p = nearest(s.points, t)}
						<td>{p && Math.abs(p.t - t) < Math.max(30000, (tMax - tMin) / 100) ? format(p.v) : '–'}</td>
					{/each}
				</tr>
			{/each}
		</tbody>
	</table>
</figure>

<style>
	.chart {
		margin: 0;
		min-width: 0;
	}
	.plot {
		position: relative;
		width: 100%;
	}
	svg {
		display: block;
		touch-action: pan-y; /* horizontal drag scrubs, vertical swipe scrolls */
		user-select: none;
		-webkit-user-select: none;
		cursor: crosshair;
	}
	.grid {
		stroke: var(--chart-grid);
		stroke-width: 1;
	}
	.baseline {
		stroke: var(--chart-axis);
		stroke-width: 1;
	}
	.tick {
		fill: var(--text-muted);
		font-size: 11px;
		font-variant-numeric: tabular-nums;
	}
	.line {
		fill: none;
		stroke-width: 2;
		stroke-linejoin: round;
		stroke-linecap: round;
	}
	.crosshair {
		stroke: var(--chart-axis);
		stroke-width: 1;
	}
	.dot {
		stroke: var(--surface);
		stroke-width: 2;
	}
	.empty-chart {
		display: grid;
		place-items: center;
		height: 100%;
		color: var(--text-muted);
		border: 1px dashed var(--border);
		border-radius: var(--radius-sm);
	}
	.legend {
		display: flex;
		flex-wrap: wrap;
		gap: 0.25rem 1rem;
		list-style: none;
		margin: 0 0 0.5rem;
		padding: 0;
		font-size: 0.8125rem;
	}
	.legend li {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
	}
	.legend .val {
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}
	.legend .name {
		color: var(--text-muted);
	}
	.swatch {
		display: inline-block;
		width: 10px;
		height: 10px;
		border-radius: 3px;
		flex-shrink: 0;
	}
	.tooltip {
		position: absolute;
		top: 0;
		transform: translateX(12px);
		pointer-events: none;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		box-shadow: 0 4px 16px rgba(0, 0, 0, 0.25);
		padding: 0.4rem 0.6rem;
		font-size: 0.75rem;
		min-width: 7rem;
		z-index: 2;
	}
	.tooltip.flip {
		transform: translateX(calc(-100% - 12px));
	}
	.tt-time {
		color: var(--text-muted);
		margin-bottom: 0.2rem;
	}
	.tt-row {
		display: flex;
		align-items: center;
		gap: 0.4rem;
		white-space: nowrap;
		font-variant-numeric: tabular-nums;
	}
</style>
