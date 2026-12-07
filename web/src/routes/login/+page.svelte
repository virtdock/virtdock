<script lang="ts">
	import Logo from '#lib/components/Logo.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import { session } from '#lib/stores/session.svelte.ts';

	let username = $state('');
	let password = $state('');
	let error = $state(page.url.searchParams.get('error') ?? '');
	let busy = $state(false);

	const redirect = $derived.by(() => {
		const r = page.url.searchParams.get('redirect') ?? '/';
		return r.startsWith('/') && !r.startsWith('//') ? r : '/';
	});

	// Already signed in (or single-user mode)? Go straight in.
	$effect(() => {
		if (session.loaded && session.user) goto(redirect, { replace: true });
	});

	async function login(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await api.login(username, password);
			await session.load();
		} catch (err) {
			error = (err as Error).message;
		}
		busy = false;
	}
</script>

<svelte:head><title>Sign in · virtdock</title></svelte:head>

<div class="wrap">
	<div class="card box">
		<div class="brand">
			<Logo size={34} wordmark />
		</div>
		<h1>Sign in</h1>

		{#if error}<div class="alert" role="alert" style="margin-bottom:1rem">{error}</div>{/if}

		{#if session.config?.local === 'pam'}
			<form onsubmit={login}>
				<label class="field">
					<span>Username</span>
					<input class="input" bind:value={username} autocomplete="username" autocapitalize="off" required />
				</label>
				<label class="field">
					<span>Password</span>
					<input class="input" type="password" bind:value={password} autocomplete="current-password" required />
				</label>
				<button class="btn primary full" disabled={busy}>{busy ? 'Signing in…' : 'Sign in'}</button>
			</form>
			<p class="muted hint">Use your account on the virtdock host.</p>
		{/if}

		{#if session.config?.providers.length}
			{#if session.config.local === 'pam'}<div class="or"><span>or</span></div>{/if}
			<div class="providers">
				{#each session.config.providers as p (p.id)}
					<a class="btn full" href="/api/auth/oauth/{encodeURIComponent(p.id)}/login?redirect={encodeURIComponent(redirect)}" data-sveltekit-reload>
						<Icon name="key" size={16} /> Continue with {p.name}
					</a>
				{/each}
			</div>
		{/if}

		{#if session.loaded && session.config && session.config.local !== 'pam' && !session.config.providers.length}
			<p class="muted">No login method is configured. Enable PAM or add OAuth providers in the virtdock config.</p>
		{/if}
	</div>
</div>

<style>
	.wrap {
		min-height: 100dvh;
		display: grid;
		place-items: center;
		padding: 1rem;
	}
	.box {
		width: min(24rem, 100%);
		padding: 2rem 1.75rem;
	}
	.brand {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		font-weight: 700;
		font-size: 1.25rem;
		margin-bottom: 1.5rem;
	}
	h1 {
		font-size: 1.15rem;
		margin-bottom: 1rem;
	}
	.full {
		width: 100%;
	}
	.hint {
		font-size: 0.75rem;
		margin: 0.75rem 0 0;
	}
	.or {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		margin: 1.25rem 0;
		color: var(--text-muted);
		font-size: 0.75rem;
	}
	.or::before,
	.or::after {
		content: '';
		flex: 1;
		border-top: 1px solid var(--border);
	}
	.providers {
		display: grid;
		gap: 0.5rem;
	}
</style>
