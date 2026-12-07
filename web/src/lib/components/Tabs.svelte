<script lang="ts">
	import Icon from './Icon.svelte';

	// Tab strip that scrolls horizontally on small screens.
	let {
		tabs,
		active,
		href
	}: { tabs: { id: string; label: string; icon?: string }[]; active: string; href: (id: string) => string } = $props();
</script>

<nav class="tabs" aria-label="Sections">
	{#each tabs as t (t.id)}
		<a href={href(t.id)} class:active={t.id === active} aria-current={t.id === active ? 'page' : undefined} data-sveltekit-noscroll data-sveltekit-replacestate>
			{#if t.icon}<Icon name={t.icon} size={16} />{/if}
			{t.label}
		</a>
	{/each}
</nav>

<style>
	.tabs {
		display: flex;
		gap: 0.25rem;
		overflow-x: auto;
		scrollbar-width: none;
		border-bottom: 1px solid var(--border);
		margin-bottom: 1rem;
	}
	a {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		padding: 0.6rem 0.85rem;
		color: var(--text-muted);
		border-bottom: 2px solid transparent;
		white-space: nowrap;
		font-weight: 500;
		margin-bottom: -1px;
	}
	a:hover {
		color: var(--text);
		text-decoration: none;
	}
	a.active {
		color: var(--text);
		border-bottom-color: var(--accent);
	}
</style>
