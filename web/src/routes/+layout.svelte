<script lang="ts">
	import '../app.css';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { setUnauthorizedHandler } from '#lib/api.ts';
	import Toasts from '#lib/components/Toasts.svelte';
	import { installPlugins } from '#lib/plugins/index.ts';
	import { runtimePlugins } from '#lib/plugins/runtime.svelte.ts';
	import Header from '#lib/shell/Header.svelte';
	import Pending from '#lib/shell/Pending.svelte';
	import Sidebar from '#lib/shell/Sidebar.svelte';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';
	import { theme } from '#lib/stores/theme.svelte.ts';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();
	let menuOpen = $state(false);

	const isLogin = $derived(page.url.pathname === '/login');

	installPlugins();
	theme.init();

	function toLogin() {
		live.stop();
		session.user = null;
		if (page.url.pathname !== '/login') {
			goto(`/login?redirect=${encodeURIComponent(page.url.pathname + page.url.search)}`);
		}
	}
	setUnauthorizedHandler(toLogin);

	onMount(() => {
		session.load().then((u) => {
			if (!u) toLogin();
		});
	});

	const pending = $derived(session.user?.role === 'pending');

	// Start live updates once signed in and approved.
	$effect(() => {
		if (session.user && !pending && !isLogin) live.start();
	});

	// Plugins installed at runtime: load their UI, and again when they change.
	$effect(() => {
		void live.pluginsRev;
		if (session.user && !pending && !isLogin) runtimePlugins.load();
	});
</script>

{#if isLogin}
	{@render children()}
{:else if !session.loaded || !session.user}
	<div class="boot" aria-busy="true">Loading…</div>
{:else if pending}
	<Pending />
{:else}
	<a class="skip" href="#main">Skip to content</a>
	<Sidebar bind:open={menuOpen} />
	<div class="main-col">
		<Header onMenu={() => (menuOpen = true)} />
		<main id="main">
			{@render children()}
		</main>
	</div>
{/if}

<Toasts />

<style>
	.main-col {
		margin-left: var(--sidebar-w);
		min-height: 100dvh;
		display: flex;
		flex-direction: column;
	}
	main {
		flex: 1;
		width: 100%;
		padding: 1.5rem;
		padding-bottom: calc(2rem + env(safe-area-inset-bottom));
	}
	@media (max-width: 991.98px) {
		.main-col {
			margin-left: 0;
		}
	}
	@media (max-width: 640px) {
		main {
			padding: 1rem 0.75rem;
		}
	}
	.boot {
		display: grid;
		place-items: center;
		min-height: 100dvh;
		color: var(--text-muted);
	}
	.skip {
		position: absolute;
		left: -999px;
		top: 0.5rem;
		z-index: 200;
		background: var(--accent);
		color: var(--accent-fg);
		padding: 0.5rem 1rem;
		border-radius: var(--radius-sm);
	}
	.skip:focus {
		left: 0.5rem;
	}
</style>
