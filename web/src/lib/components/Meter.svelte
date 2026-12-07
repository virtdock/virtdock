<script lang="ts">
	import Icon from './Icon.svelte';

	// Horizontal utilisation bar. Above `warnAt` the bar switches to the
	// critical status colour and gains an icon (never colour alone).
	let { value, label, warnAt = 90 }: { value: number | undefined; label?: string; warnAt?: number } = $props();
	const v = $derived(Math.max(0, Math.min(100, value ?? 0)));
	const hot = $derived((value ?? 0) >= warnAt);
</script>

<div class="meter" title={label}>
	<span class="val">
		{#if hot}<Icon name="alert" size={12} label="High" />{/if}
		{value === undefined ? '–' : `${value.toFixed(0)}%`}
	</span>
	<span
		class="track"
		role="meter"
		aria-valuenow={v}
		aria-valuemin={0}
		aria-valuemax={100}
		aria-label={label ?? 'Utilisation'}
	>
		<span class="fill" class:hot style="width:{v}%"></span>
	</span>
</div>

<style>
	.meter {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		min-width: 6.5rem;
	}
	.val {
		display: inline-flex;
		align-items: center;
		gap: 0.15rem;
		min-width: 2.9rem;
		font-variant-numeric: tabular-nums;
		font-size: 0.8125rem;
	}
	.val :global(.icon) {
		color: var(--critical-text);
	}
	.track {
		flex: 1;
		height: 6px;
		border-radius: 3px;
		background: var(--surface-2);
		overflow: hidden;
		min-width: 3rem;
	}
	.fill {
		display: block;
		height: 100%;
		border-radius: 3px;
		background: var(--accent);
		transition: width 0.4s ease;
	}
	.fill.hot {
		background: var(--critical);
	}
</style>
