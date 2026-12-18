<script lang="ts">
	import { LIVE_MAX, RANGES, timeRange } from '../stores/range.svelte';

	/** value: bind a range of the page's own (minutes) instead of the
	 * shared one the dashboard and node pages use. */
	let { value = $bindable() }: { value?: number } = $props();
	const current = $derived(value ?? timeRange.minutes);
	function pick(minutes: number) {
		if (value !== undefined) value = minutes;
		else timeRange.set(minutes);
	}
</script>

<div class="filters">
	<span class="muted">Time range</span>
	<div class="seg" role="radiogroup" aria-label="Time range">
		{#each RANGES as r (r.minutes)}
			<button role="radio" aria-checked={current === r.minutes} class:on={current === r.minutes} onclick={() => pick(r.minutes)}
				title={r.minutes > LIVE_MAX ? 'Averages from the metric history' : undefined}>{r.label}</button>
		{/each}
	</div>
</div>
