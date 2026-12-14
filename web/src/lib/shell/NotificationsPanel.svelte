<script lang="ts">
	import Icon from '../components/Icon.svelte';
	import { api, type Notification } from '../api';
	import { clock, dateTime } from '../format';
	import { bellLevel, openCount, subjectHref, subjectLabel } from '../notifications';
	import { live } from '../stores/live.svelte';
	import { session } from '../stores/session.svelte';
	import { toasts } from '../stores/toast.svelte';

	let open = $state(false);
	let showDismissed = $state(false);
	let busy = $state(false);

	const count = $derived(openCount(live.notifications));
	const level = $derived(bellLevel(live.notifications));
	const active = $derived(live.notifications.filter((n) => n.state === 'open'));
	const dismissed = $derived(live.notifications.filter((n) => n.state === 'dismissed'));
	const canDismiss = $derived(session.can('operator'));

	/** Today: the time; earlier: date and time. */
	function when(t: string): string {
		return new Date(t).toDateString() === new Date().toDateString() ? clock(t) : dateTime(t);
	}

	async function dismiss(n: Notification) {
		busy = true;
		try {
			live.notifications = live.notifications.map((x) => (x.id === n.id ? { ...x, state: 'dismissed' } : x));
			await api.dismissNotification(n.id);
		} catch (e) {
			toasts.push('error', `Couldn't dismiss: ${(e as Error).message}`);
			live.loadNotifications();
		} finally {
			busy = false;
		}
	}

	async function dismissAll() {
		busy = true;
		try {
			await api.dismissAllNotifications();
		} catch (e) {
			toasts.push('error', `Couldn't dismiss: ${(e as Error).message}`);
		} finally {
			live.loadNotifications();
			busy = false;
		}
	}
</script>

<svelte:window onclick={() => (open = false)} onkeydown={(e) => e.key === 'Escape' && (open = false)} />

<div class="bell">
	<button
		class="btn ghost icon"
		aria-haspopup="dialog"
		aria-expanded={open}
		aria-label={count ? `${count} notification${count === 1 ? '' : 's'} need attention` : 'Notifications'}
		title="Notifications"
		onclick={(e) => {
			e.stopPropagation();
			open = !open;
		}}
	>
		<Icon name="bell" />
		{#if count}
			<span class="badge {level}">{count > 99 ? '99+' : count}</span>
		{/if}
	</button>

	{#if open}
		<div class="panel" role="dialog" aria-label="Notifications" tabindex="-1" onclick={(e) => e.stopPropagation()}>
			<div class="head">
				<strong>Needs attention{count ? ` (${count})` : ''}</strong>
				{#if canDismiss && count > 1}
					<button class="btn ghost sm" disabled={busy} onclick={dismissAll}>Dismiss all</button>
				{/if}
			</div>

			{#if !active.length}
				<p class="empty muted"><Icon name="circle-check" size={18} /> Nothing needs attention.</p>
			{/if}

			<ul class="list">
				{#each active as n (n.id)}
					{@render item(n, true)}
				{/each}
			</ul>

			{#if dismissed.length}
				<button class="more" onclick={() => (showDismissed = !showDismissed)} aria-expanded={showDismissed}>
					<Icon name={showDismissed ? 'chevron-down' : 'chevron-right'} size={14} /> Dismissed recently ({dismissed.length})
				</button>
				{#if showDismissed}
					<ul class="list dim">
						{#each dismissed as n (n.id)}
							{@render item(n, false)}
						{/each}
					</ul>
				{/if}
			{/if}
		</div>
	{/if}
</div>

{#snippet item(n: Notification, isOpen: boolean)}
	{@const href = subjectHref(n)}
	<li class="item">
		<span class="sev {n.severity}"><Icon name={n.severity === 'error' ? 'circle-x' : 'alert'} size={18} /></span>
		<div class="body">
			<div class="top">
				<span class="title">{n.title}</span>
				<span class="where muted small" title={dateTime(n.lastSeen)}>{n.node ? `${n.node} · ` : ''}{when(n.lastSeen)}</span>
			</div>
			{#if n.message}<pre class="msg">{n.message}</pre>{/if}
			{#if n.count > 1}
				<div class="muted small">×{n.count} since {when(n.firstSeen)}, last at {when(n.lastSeen)}</div>
			{/if}
			{#if !isOpen && n.dismissedBy}
				<div class="muted small">Dismissed by {n.dismissedBy}{n.dismissedAt ? ` at ${when(n.dismissedAt)}` : ''}</div>
			{/if}
			<div class="actions">
				{#if href}<a class="btn sm" {href} onclick={() => (open = false)}>{subjectLabel(n)}</a>{/if}
				{#if isOpen && canDismiss}
					<button class="btn sm ghost" disabled={busy} onclick={() => dismiss(n)}>Dismiss</button>
				{/if}
			</div>
		</div>
	</li>
{/snippet}

<style>
	.bell {
		position: relative;
	}
	.bell > .btn {
		position: relative;
	}
	.badge {
		position: absolute;
		top: 0.1rem;
		right: 0.05rem;
		min-width: 1.05rem;
		height: 1.05rem;
		padding: 0 0.25rem;
		border-radius: 999px;
		font-size: 0.65rem;
		font-weight: 700;
		line-height: 1.05rem;
		text-align: center;
		color: #1a1a1a;
		background: var(--warning);
	}
	.badge.error {
		color: #fff;
		background: var(--critical);
	}
	.panel {
		position: absolute;
		right: 0;
		top: calc(100% + 0.4rem);
		width: min(30rem, calc(100vw - 1rem));
		max-height: min(36rem, calc(100vh - var(--header-h) - 1rem));
		overflow-y: auto;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		box-shadow: 0 10px 30px rgba(0, 0, 0, 0.3);
		padding: 0.35rem 0;
		z-index: 50;
	}
	/* On phones the bell is not at the right edge (theme and user buttons
	   follow it), so a panel anchored to it runs off the left of the screen.
	   Span the header instead: the header's backdrop-filter makes it the
	   containing block of this fixed panel. */
	@media (max-width: 640px) {
		.panel {
			position: fixed;
			left: 0.5rem;
			right: 0.5rem;
			width: auto;
		}
	}
	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 0.5rem;
		padding: 0.45rem 0.85rem 0.55rem;
		border-bottom: 1px solid var(--border);
	}
	.empty {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		margin: 0;
		padding: 1rem 0.85rem;
	}
	.list {
		list-style: none;
		margin: 0;
		padding: 0;
	}
	.list.dim {
		opacity: 0.75;
	}
	.item {
		display: flex;
		gap: 0.6rem;
		padding: 0.7rem 0.85rem;
		border-bottom: 1px solid var(--border);
	}
	.sev {
		flex: none;
		padding-top: 0.1rem;
		color: var(--warning);
	}
	.sev.error {
		color: var(--critical-text);
	}
	.body {
		min-width: 0;
		flex: 1;
		display: grid;
		gap: 0.3rem;
	}
	.top {
		display: flex;
		justify-content: space-between;
		gap: 0.75rem;
	}
	.title {
		font-weight: 600;
	}
	.where {
		flex: none;
		white-space: nowrap;
	}
	.msg {
		margin: 0;
		font-family: var(--mono);
		font-size: 0.75rem;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		color: var(--text-muted);
	}
	.actions {
		display: flex;
		justify-content: flex-end;
		gap: 0.4rem;
	}
	.actions .btn {
		text-decoration: none;
	}
	.more {
		all: unset;
		display: flex;
		align-items: center;
		gap: 0.35rem;
		width: 100%;
		box-sizing: border-box;
		padding: 0.6rem 0.85rem;
		font-size: 0.8rem;
		color: var(--text-muted);
		cursor: pointer;
	}
	.more:hover,
	.more:focus-visible {
		background: var(--hover);
	}
</style>
