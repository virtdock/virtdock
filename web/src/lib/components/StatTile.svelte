<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';
	import Sparkline from './Sparkline.svelte';

	let {
		label,
		value,
		sub,
		icon,
		trend,
		trendMax,
		children
	}: {
		label: string;
		value: string;
		sub?: string;
		icon?: string;
		trend?: number[];
		trendMax?: number;
		children?: Snippet;
	} = $props();
</script>

<div class="card tile">
	<div class="head">
		<span class="label">{label}</span>
		{#if icon}<span class="ico"><Icon name={icon} size={16} /></span>{/if}
	</div>
	<div class="value">{value}</div>
	{#if sub}<div class="sub muted">{sub}</div>{/if}
	{#if children}{@render children()}{/if}
	{#if trend && trend.length > 1}
		<div class="trend"><Sparkline values={trend} max={trendMax} /></div>
	{/if}
</div>

<style>
	.tile {
		padding: 1rem;
		display: flex;
		flex-direction: column;
		gap: 0.15rem;
		height: 100%;
	}
	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}
	.label {
		font-size: 0.6875rem;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--text-muted);
	}
	.ico {
		display: grid;
		place-items: center;
		width: 2rem;
		height: 2rem;
		border-radius: var(--radius-sm);
		background: var(--accent-soft);
		color: var(--accent);
	}
	.value {
		font-size: 1.625rem;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
		line-height: 1.2;
	}
	.sub {
		font-size: 0.8125rem;
	}
	.trend {
		margin-top: auto;
		padding-top: 0.5rem;
	}
</style>
