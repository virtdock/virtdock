<script lang="ts">
	// An XML editor (CodeMirror): syntax colours, folding of elements,
	// search and replace (Ctrl/Cmd-F), line-wise Home/End, undo, and a mark
	// where the XML isn't well-formed. CodeMirror is loaded when the first
	// editor opens; until then, a plain textarea shows the text.
	import { onDestroy, onMount } from 'svelte';
	import type { EditorView } from '@codemirror/view';

	let {
		value = $bindable(''),
		readonly = false,
		label,
		rows = 28
	}: { value?: string; readonly?: boolean; label: string; rows?: number } = $props();

	let host = $state<HTMLDivElement>();
	let view: EditorView | undefined;
	let setText: ((v: EditorView, text: string) => void) | undefined;
	let loaded = $state(false);

	onMount(async () => {
		const m = await import('./xml-editor');
		if (!host) return; // closed meanwhile
		setText = m.setText;
		view = m.createEditor(host, { doc: value, readOnly: readonly, label, onChange: (text) => (value = text) });
		loaded = true;
	});
	onDestroy(() => view?.destroy());

	// Text set from outside (loaded, Discard) goes into the editor. Typing
	// sets value to what the editor already has, so this does nothing then.
	$effect(() => {
		const text = value;
		if (loaded && view && setText) setText(view, text);
	});
</script>

<div class="xml-editor" style="--rows:{rows}" bind:this={host}>
	{#if !loaded}
		<textarea class="fallback" readonly aria-label={label} spellcheck="false" wrap="off">{value}</textarea>
	{/if}
</div>

<style>
	.xml-editor {
		height: calc(var(--rows) * 1.5em);
		min-height: 10rem;
		resize: vertical;
		overflow: hidden;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface);
		font-size: 0.8125rem;
	}
	.xml-editor:focus-within {
		border-color: var(--accent);
		outline: 2px solid color-mix(in oklab, var(--accent) 35%, transparent);
	}
	.fallback {
		all: unset;
		box-sizing: border-box;
		display: block;
		width: 100%;
		height: 100%;
		padding: 0.25rem 0.75rem;
		white-space: pre;
		overflow: auto;
		font-family: var(--mono, ui-monospace, SFMono-Regular, Menlo, monospace);
		line-height: 1.5;
		color: var(--text-muted);
	}
</style>
