<script lang="ts">
	import { RANGES, timeRange } from '../stores/range.svelte';
</script>

<div class="filters">
	<span class="muted">Time range</span>
	<div class="seg" role="radiogroup" aria-label="Time range">
		{#each RANGES as r (r.minutes)}
			<button role="radio" aria-checked={timeRange.minutes === r.minutes} class:on={timeRange.minutes === r.minutes} onclick={() => timeRange.set(r.minutes)}>{r.label}</button>
		{/each}
	</div>
</div>
