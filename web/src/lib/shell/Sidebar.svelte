<script lang="ts">
	import Logo from '../components/Logo.svelte';
	import { page } from '$app/state';
	import Icon from '../components/Icon.svelte';
	import { registry } from '../plugins/registry.svelte';
	import { live } from '../stores/live.svelte';
	import { session } from '../stores/session.svelte';

	let { open = $bindable(false) }: { open?: boolean } = $props();

	const sections = $derived.by(() => {
		// A temporary rebuilt on every derivation, not reactive state.
		// eslint-disable-next-line svelte/prefer-svelte-reactivity
		const m = new Map<string, typeof registry.nav>();
		for (const i of registry.nav.filter((x) => !x.role || session.can(x.role))) {
			const k = i.section ?? '';
			m.set(k, [...(m.get(k) ?? []), i]);
		}
		return [...m.entries()];
	});

	const isActive = (href: string) =>
		href === '/' ? page.url.pathname === '/' : page.url.pathname === href || page.url.pathname.startsWith(href + '/');
</script>

{#snippet navList(section: string, items: typeof registry.nav)}
	{#if section}<div class="section">{section}</div>{/if}
	<ul>
		{#each items as item (item.id)}
			<li>
				<a href={item.href} class:active={isActive(item.href)} aria-current={isActive(item.href) ? 'page' : undefined} onclick={() => (open = false)}>
					<Icon name={item.icon} />
					<span class="name">{item.label}</span>
					{#if item.badge?.()}<span class="badge-count" title="Running">{item.badge()}</span>{/if}
				</a>
			</li>
		{/each}
	</ul>
{/snippet}

{#if open}
	<button class="scrim" aria-label="Close menu" onclick={() => (open = false)}></button>
{/if}

<aside class="sidebar" class:open aria-label="Main navigation">
	<div class="brand">
		<a href="/" class="logo" onclick={() => (open = false)}>
			<Logo wordmark />
		</a>
		<button class="btn ghost icon close" aria-label="Close menu" onclick={() => (open = false)}><Icon name="x" /></button>
	</div>

	<nav>
		<!-- Core pages, then the nodes, then sections such as Plugins. -->
		{#each sections.filter(([s]) => !s) as [section, items] (section)}
			{@render navList(section, items)}
		{/each}

		{#if live.nodes.length}
			<div class="section">Nodes</div>
			<ul>
				{#each live.nodes as n (n.id)}
					<li>
						<a href="/nodes/{n.id}" class:active={isActive(`/nodes/${n.id}`)} onclick={() => (open = false)}>
							<span class="dot {n.status}" aria-hidden="true"></span>
							<span class="name">{n.name}</span>
							<span class="sr-only">({n.status})</span>
							{#if n.status === 'online'}<span class="count" title="Running VMs">{n.domains.running}</span>{/if}
						</a>
					</li>
				{/each}
			</ul>
		{/if}

		{#each sections.filter(([s]) => s) as [section, items] (section)}
			{@render navList(section, items)}
		{/each}

	</nav>
</aside>

<style>
	.sidebar {
		position: fixed;
		inset: 0 auto 0 0;
		width: var(--sidebar-w);
		background: var(--sidebar-bg);
		color: var(--sidebar-fg);
		border-right: 1px solid var(--sidebar-border);
		display: flex;
		flex-direction: column;
		z-index: 50;
		overflow-y: auto;
		padding-bottom: env(safe-area-inset-bottom);
	}
	.brand {
		display: flex;
		align-items: center;
		justify-content: space-between;
		height: var(--header-h);
		padding: 0 1rem 0 1.25rem;
		flex-shrink: 0;
	}
	.logo {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		color: var(--sidebar-fg);
		font-weight: 700;
		font-size: 1.05rem;
		letter-spacing: -0.01em;
	}
	.logo:hover {
		text-decoration: none;
	}
	.close {
		display: none;
		color: var(--sidebar-fg);
	}
	nav {
		padding: 0.5rem 0.75rem 1.5rem;
	}
	.section {
		padding: 1rem 0.75rem 0.4rem;
		font-size: 0.6875rem;
		font-weight: 600;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--sidebar-muted);
	}
	ul {
		list-style: none;
		margin: 0;
		padding: 0;
	}
	nav a {
		display: flex;
		align-items: center;
		gap: 0.7rem;
		padding: 0.5rem 0.75rem;
		min-height: 2.5rem;
		border-radius: var(--radius-sm);
		color: var(--sidebar-fg);
		opacity: 0.82;
	}
	nav a:hover {
		opacity: 1;
		text-decoration: none;
		background: var(--sidebar-active);
	}
	nav a.active {
		opacity: 1;
		background: var(--sidebar-active);
		font-weight: 600;
		box-shadow: inset 3px 0 0 var(--accent);
	}
	.name {
		flex: 1;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.count {
		font-size: 0.75rem;
		color: var(--sidebar-muted);
		font-variant-numeric: tabular-nums;
	}
	.badge-count {
		min-width: 1.25rem;
		padding: 0 0.35rem;
		border-radius: 999px;
		background: var(--accent);
		color: var(--accent-fg);
		font-size: 0.7rem;
		font-weight: 600;
		line-height: 1.25rem;
		text-align: center;
		font-variant-numeric: tabular-nums;
	}
	.dot {
		width: 8px;
		height: 8px;
		margin: 0 5px;
		border-radius: 50%;
		background: var(--warning);
		flex-shrink: 0;
	}
	.dot.online {
		background: var(--good);
	}
	.dot.error {
		background: var(--critical);
	}
	.scrim {
		display: none;
	}

	/* Off-canvas drawer below the desktop breakpoint. */
	@media (max-width: 991.98px) {
		.sidebar {
			width: min(18rem, 85vw);
			transform: translateX(-100%);
			transition: transform 0.2s ease;
			box-shadow: none;
		}
		.sidebar.open {
			transform: none;
			box-shadow: 0 0 40px rgba(0, 0, 0, 0.45);
		}
		.close {
			display: inline-flex;
		}
		.scrim {
			display: block;
			position: fixed;
			inset: 0;
			z-index: 49;
			border: 0;
			background: rgba(5, 10, 20, 0.5);
		}
	}
</style>
