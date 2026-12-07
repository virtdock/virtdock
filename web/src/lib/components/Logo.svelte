<script lang="ts">
	import { LOGO_VIEWBOX, logoShapes } from '../brand';

	// The virtdock mark in the current theme's accent colour; with
	// `wordmark`, followed by the product name.
	let { size = 26, wordmark = false }: { size?: number; wordmark?: boolean } = $props();

	const shapes = logoShapes('var(--accent)', 'var(--accent-fg)');
</script>

<span class="logo">
	<!-- eslint-disable-next-line svelte/no-at-html-tags -- constant markup from brand.ts, no user input -->
	<svg viewBox={LOGO_VIEWBOX} width={size} height={size} aria-hidden="true">{@html shapes}</svg>
	{#if wordmark}<span class="name">virtdock</span>{/if}
</span>

<style>
	.logo {
		display: inline-flex;
		align-items: center;
		gap: 0.6rem;
		font-weight: 700;
	}
	svg {
		flex-shrink: 0;
	}
</style>
