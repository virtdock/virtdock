<script lang="ts">
	import Logo from '../components/Logo.svelte';
	import { goto } from '$app/navigation';
	import Icon from '../components/Icon.svelte';
	import NotificationsPanel from './NotificationsPanel.svelte';
	import { live } from '../stores/live.svelte';
	import { session } from '../stores/session.svelte';
	import { theme } from '../stores/theme.svelte';

	let { onMenu }: { onMenu: () => void } = $props();
	let menuOpen = $state(false);

	const initials = $derived(
		(session.user?.name || session.user?.login || '?')
			.split(/\s+/)
			.map((p) => p[0])
			.slice(0, 2)
			.join('')
			.toUpperCase()
	);

	async function logout() {
		menuOpen = false;
		await session.logout();
		live.stop();
		goto('/login');
	}
</script>

<svelte:window onclick={() => (menuOpen = false)} onkeydown={(e) => e.key === 'Escape' && (menuOpen = false)} />

<header class="header">
	<button class="btn ghost icon burger" aria-label="Open menu" onclick={onMenu}><Icon name="menu" /></button>
	<a href="/" class="mobile-brand"><Logo size={22} wordmark /></a>

	<span class="spacer"></span>

	<span class="live" class:on={live.connected} title={live.connected ? 'Live updates connected' : 'Reconnecting…'}>
		<span class="pulse" aria-hidden="true"></span>
		<span class="live-text">{live.connected ? 'Live' : 'Offline'}</span>
	</span>

	<NotificationsPanel />

	<button
		class="btn ghost icon"
		onclick={() => theme.toggle()}
		aria-label={theme.resolved === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'}
		title={theme.resolved === 'dark' ? 'Light mode' : 'Dark mode'}
	>
		<Icon name={theme.resolved === 'dark' ? 'sun' : 'moon'} />
	</button>

	<div class="user">
		<button
			class="btn ghost user-btn"
			aria-haspopup="menu"
			aria-expanded={menuOpen}
			onclick={(e) => {
				e.stopPropagation();
				menuOpen = !menuOpen;
			}}
		>
			{#if session.user?.avatar}
				<img class="avatar" src={session.user.avatar} alt="" />
			{:else}
				<span class="avatar">{initials}</span>
			{/if}
			<span class="who">
				<span class="uname">{session.user?.name ?? ''}</span>
				<span class="prov">{session.user?.provider === 'local' ? 'Local user' : session.user?.provider}</span>
			</span>
		</button>
		{#if menuOpen}
			<div class="menu" role="menu">
				<div class="menu-head">
					<strong>{session.user?.name}</strong>
					<span class="muted">{session.user?.email || session.user?.login}</span>
				</div>
				<a role="menuitem" href="/settings"><Icon name="settings" size={16} /> Settings</a>
				{#if session.config?.local !== 'none'}
					<button role="menuitem" onclick={logout}><Icon name="logout" size={16} /> Sign out</button>
				{/if}
			</div>
		{/if}
	</div>
</header>

<style>
	.header {
		position: sticky;
		top: 0;
		z-index: 40;
		display: flex;
		align-items: center;
		gap: 0.35rem;
		height: var(--header-h);
		padding: 0 1rem 0 1.5rem;
		padding-top: env(safe-area-inset-top);
		background: color-mix(in oklab, var(--surface) 88%, transparent);
		backdrop-filter: saturate(1.4) blur(8px);
		border-bottom: 1px solid var(--border);
	}
	.burger,
	.mobile-brand {
		display: none;
	}
	.mobile-brand {
		font-weight: 700;
		color: var(--text);
	}
	.live {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		margin-right: 0.5rem;
		font-size: 0.75rem;
		color: var(--text-muted);
	}
	.pulse {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--warning);
	}
	.live.on .pulse {
		background: var(--good);
		box-shadow: 0 0 0 0 color-mix(in oklab, var(--good) 60%, transparent);
		animation: pulse 2s infinite;
	}
	@keyframes pulse {
		70% {
			box-shadow: 0 0 0 6px transparent;
		}
	}
	.user {
		position: relative;
	}
	.user-btn {
		gap: 0.6rem;
		padding: 0.25rem 0.5rem;
		text-align: left;
	}
	.avatar {
		display: grid;
		place-items: center;
		width: 2rem;
		height: 2rem;
		border-radius: 50%;
		background: var(--accent-soft);
		color: var(--accent);
		font-size: 0.75rem;
		font-weight: 700;
		object-fit: cover;
	}
	.who {
		display: flex;
		flex-direction: column;
		line-height: 1.2;
	}
	.uname {
		font-weight: 600;
		max-width: 12rem;
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.prov {
		font-size: 0.75rem;
		color: var(--text-muted);
	}
	.menu {
		position: absolute;
		right: 0;
		top: calc(100% + 0.4rem);
		min-width: 14rem;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		box-shadow: 0 10px 30px rgba(0, 0, 0, 0.3);
		padding: 0.35rem;
		display: grid;
	}
	.menu-head {
		display: grid;
		padding: 0.5rem 0.65rem 0.6rem;
		border-bottom: 1px solid var(--border);
		margin-bottom: 0.3rem;
	}
	.menu a,
	.menu button {
		all: unset;
		display: flex;
		align-items: center;
		gap: 0.6rem;
		padding: 0.55rem 0.65rem;
		border-radius: var(--radius-sm);
		cursor: pointer;
		color: var(--text);
	}
	.menu a:hover,
	.menu button:hover,
	.menu a:focus-visible,
	.menu button:focus-visible {
		background: var(--hover);
		text-decoration: none;
	}

	@media (max-width: 991.98px) {
		.header {
			padding-left: 0.5rem;
		}
		.burger,
		.mobile-brand {
			display: inline-flex;
		}
	}
	@media (max-width: 640px) {
		.who,
		.live-text {
			display: none;
		}
	}
</style>
