<script lang="ts">
	// Tiny trend line for stat tiles. Decorative: the tile states the value.
	let { values, max, slot = 1 }: { values: number[]; max?: number; slot?: number } = $props();
	const w = 120,
		h = 32;
	const d = $derived.by(() => {
		if (values.length < 2) return '';
		const top = max ?? Math.max(...values, 1);
		return values
			.map((v, i) => `${i ? 'L' : 'M'}${((i / (values.length - 1)) * w).toFixed(1)},${(h - 2 - (Math.min(v, top) / top) * (h - 4)).toFixed(1)}`)
			.join('');
	});
</script>

<svg viewBox="0 0 {w} {h}" preserveAspectRatio="none" aria-hidden="true">
	<path {d} stroke="var(--series-{slot})" />
</svg>

<style>
	svg {
		display: block;
		width: 100%;
		height: 32px;
	}
	path {
		fill: none;
		stroke-width: 2;
		vector-effect: non-scaling-stroke;
		stroke-linejoin: round;
	}
</style>
