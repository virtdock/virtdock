<script lang="ts">
	import { api } from '../api';
	import Logo from '../components/Logo.svelte';
	import { session } from '../stores/session.svelte';

	// Shown instead of the app while the signed-in user waits for an admin.
	// While virtdock has no admin at all, the setup token from the server log
	// makes this user the admin.
	let token = $state('');
	let error = $state('');
	let busy = $state(false);

	async function claim(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await api.claimAdmin(token.trim());
			await session.load();
		} catch (err) {
			error = (err as Error).message;
		}
		busy = false;
	}

	async function check() {
		busy = true;
		await session.load();
		busy = false;
	}

	async function signOut() {
		await session.logout();
		location.href = '/login';
	}
</script>

<svelte:head><title>Waiting for approval · virtdock</title></svelte:head>

<div class="wrap">
	<div class="card box">
		<div class="brand"><Logo size={34} wordmark /></div>

		{#if session.config?.setup}
			<h1>Set up virtdock</h1>
			<p>
				virtdock has no admin yet. Enter the <strong>setup token</strong> to become the admin. It is in
				the server log, on the line that says <code>setupToken=…</code>.
			</p>
			<pre class="cmd">journalctl -u virtdock | grep setupToken
docker compose logs virtdock | grep setupToken
kubectl logs deploy/virtdock | grep setupToken</pre>
			{#if error}<div class="alert" role="alert">{error}</div>{/if}
			<form onsubmit={claim}>
				<label class="field">
					<span>Setup token</span>
					<input class="input mono" bind:value={token} autocomplete="off" autocapitalize="off" spellcheck="false" required />
				</label>
				<button class="btn primary full" disabled={busy || !token.trim()}>{busy ? 'Checking…' : 'Become admin'}</button>
			</form>
		{:else}
			<h1>Waiting for approval</h1>
			<p>
				You are signed in as <strong>{session.user?.name}</strong>{#if session.user?.email}&nbsp;({session.user.email}){/if}.
				An admin has to approve your account before you can use virtdock.
			</p>
			<button class="btn primary full" onclick={check} disabled={busy}>Check again</button>
		{/if}

		<button class="btn ghost full signout" onclick={signOut}>Sign out</button>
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
		width: min(28rem, 100%);
		padding: 2rem 1.75rem;
	}
	.brand {
		margin-bottom: 1.5rem;
		font-size: 1.25rem;
	}
	h1 {
		font-size: 1.15rem;
		margin-bottom: 0.75rem;
	}
	p {
		color: var(--text-muted);
		line-height: 1.5;
	}
	.cmd {
		font-size: 0.75rem;
		background: var(--surface-2);
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		padding: 0.6rem 0.75rem;
		overflow-x: auto;
		margin: 0.75rem 0 1rem;
	}
	.alert {
		margin-bottom: 1rem;
	}
	.full {
		width: 100%;
	}
	.signout {
		margin-top: 0.5rem;
	}
</style>
