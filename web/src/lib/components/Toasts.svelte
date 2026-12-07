<script lang="ts">
	import { toasts } from '../stores/toast.svelte';
	import Icon from './Icon.svelte';

	const icon = { info: 'info', success: 'circle-check', error: 'circle-x' } as const;
</script>

<div class="toasts" role="status" aria-live="polite">
	{#each toasts.items as t (t.id)}
		<div class="toast {t.kind}">
			<Icon name={icon[t.kind]} />
			<span class="msg">{t.message}</span>
			<button class="btn ghost icon sm" aria-label="Dismiss" onclick={() => toasts.dismiss(t.id)}><Icon name="x" size={16} /></button>
		</div>
	{/each}
</div>

<style>
	.toasts {
		position: fixed;
		right: 1rem;
		bottom: calc(1rem + env(safe-area-inset-bottom));
		display: grid;
		gap: 0.5rem;
		z-index: 100;
		width: min(24rem, calc(100vw - 2rem));
	}
	.toast {
		display: flex;
		align-items: flex-start;
		gap: 0.6rem;
		padding: 0.6rem 0.5rem 0.6rem 0.85rem;
		background: var(--surface);
		border: 1px solid var(--border);
		border-left: 3px solid var(--accent);
		border-radius: var(--radius-sm);
		box-shadow: 0 8px 24px rgba(0, 0, 0, 0.3);
		animation: slide 0.18s ease-out;
	}
	.toast > :global(.icon) {
		margin-top: 0.1rem;
	}
	.success {
		border-left-color: var(--good);
	}
	.success > :global(.icon) {
		color: var(--good-text);
	}
	.error {
		border-left-color: var(--critical);
	}
	.error > :global(.icon) {
		color: var(--critical-text);
	}
	.msg {
		flex: 1;
		overflow-wrap: anywhere;
		padding-top: 0.05rem;
	}
	@keyframes slide {
		from {
			transform: translateY(8px);
			opacity: 0;
		}
	}
</style>
