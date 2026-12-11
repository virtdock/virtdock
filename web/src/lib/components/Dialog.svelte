<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';

	// Native <dialog>: focus trapping, Esc and backdrop handling for free.
	// Renders as a bottom sheet on phones.
	let {
		open = $bindable(false),
		title,
		children,
		footer,
		wide = false
	}: { open?: boolean; title: string; children: Snippet; footer?: Snippet; wide?: boolean } = $props();

	let el = $state<HTMLDialogElement>();
	// Unique per instance: several dialogs can be in the page at once.
	const uid = $props.id();
	const titleId = `dlg-${uid}`;
	$effect(() => {
		if (!el) return;
		if (open && !el.open) el.showModal();
		if (!open && el.open) el.close();
	});
</script>

<dialog
	bind:this={el}
	onclose={() => (open = false)}
	onclick={(e) => e.target === el && (open = false)}
	aria-labelledby={titleId}
	class:wide
>
	<div class="box">
		<header>
			<h2 id={titleId}>{title}</h2>
			<button class="btn ghost icon sm" onclick={() => (open = false)} aria-label="Close">
				<Icon name="x" />
			</button>
		</header>
		<div class="body">{@render children()}</div>
		{#if footer}<footer>{@render footer()}</footer>{/if}
	</div>
</dialog>

<style>
	dialog {
		padding: 0;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		width: min(32rem, calc(100vw - 2rem));
		max-height: calc(100dvh - 2rem);
		box-shadow: 0 20px 50px rgba(0, 0, 0, 0.4);
	}
	dialog.wide {
		width: min(40rem, calc(100vw - 2rem));
	}
	dialog::backdrop {
		background: rgba(5, 10, 20, 0.55);
		backdrop-filter: blur(2px);
	}
	header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 0.75rem 1rem;
		border-bottom: 1px solid var(--border);
	}
	h2 {
		font-size: 1rem;
	}
	.body {
		padding: 1rem;
		overflow: auto;
	}
	footer {
		display: flex;
		justify-content: flex-end;
		flex-wrap: wrap;
		gap: 0.5rem;
		padding: 0.75rem 1rem;
		border-top: 1px solid var(--border);
	}
	@media (max-width: 640px) {
		dialog,
		dialog.wide {
			width: 100vw;
			max-width: 100vw;
			margin: auto 0 0;
			border-radius: var(--radius) var(--radius) 0 0;
			padding-bottom: env(safe-area-inset-bottom);
		}
	}
</style>
