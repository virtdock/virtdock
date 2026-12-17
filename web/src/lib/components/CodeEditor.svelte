<script lang="ts">
	// A plain-text editor for YAML: line numbers, lines with problems marked,
	// Tab inserts spaces (YAML forbids tabs), Enter keeps the indentation.
	// Press Esc, then Tab, to move focus on.
	export type Mark = { line?: number; severity: 'error' | 'warning' | 'info'; message: string };

	let {
		value = $bindable(''),
		marks = [],
		label,
		placeholder = '',
		rows = 16,
		id
	}: { value?: string; marks?: Mark[]; label: string; placeholder?: string; rows?: number; id?: string } = $props();

	let ta = $state<HTMLTextAreaElement>();
	let gutter = $state<HTMLDivElement>();
	let tabMoves = false;

	const lines = $derived(Math.max(1, value.split('\n').length));
	const rank = { error: 3, warning: 2, info: 1 } as const;
	const byLine = $derived.by(() => {
		const m: Record<number, Mark[]> = {};
		for (const x of marks) if (x.line) (m[x.line] ??= []).push(x);
		return m;
	});
	const worst = (ms: Mark[]) => ms.reduce((a, b) => (rank[b.severity] > rank[a.severity] ? b : a)).severity;

	/** Put the cursor at a line (and column), and show it. */
	export function goto(line: number, col = 1) {
		if (!ta) return;
		const ls = value.split('\n');
		let off = 0;
		for (let i = 0; i < Math.min(line - 1, ls.length); i++) off += ls[i].length + 1;
		off += Math.min(Math.max(col - 1, 0), (ls[line - 1] ?? '').length);
		ta.focus();
		ta.setSelectionRange(off, off);
		const lh = parseFloat(getComputedStyle(ta).lineHeight) || 18;
		ta.scrollTop = Math.max(0, (line - 4) * lh);
	}

	function insert(text: string) {
		if (!ta) return;
		const { selectionStart: a, selectionEnd: b } = ta;
		// execCommand keeps the browser's undo history; fall back if it's gone.
		if (!document.execCommand?.('insertText', false, text)) {
			value = value.slice(0, a) + text + value.slice(b);
			queueMicrotask(() => ta?.setSelectionRange(a + text.length, a + text.length));
		}
	}

	function keydown(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			tabMoves = true;
			return;
		}
		if (e.key === 'Tab' && !tabMoves && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
			e.preventDefault();
			insert('  ');
			return;
		}
		tabMoves = false;
		if (e.key === 'Enter' && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && ta) {
			const start = value.lastIndexOf('\n', ta.selectionStart - 1) + 1;
			const line = value.slice(start, ta.selectionStart);
			// Keep the indentation; one level deeper after "key:", and after
			// "- key: value" line up with that key, for the item's next key.
			let indent = /^\s*/.exec(line)![0];
			if (/:\s*$/.test(line) || /^\s*- [^\s:'"][^:]*:\s+\S/.test(line)) indent += '  ';
			e.preventDefault();
			insert('\n' + indent);
		}
	}
</script>

<div class="editor" style="--rows:{rows}">
	<div class="gutter" bind:this={gutter} aria-hidden="true">
		{#each { length: lines } as _, i (i)}
			{@const ms = byLine[i + 1]}
			<div class="ln {ms ? worst(ms) : ''}" title={ms?.map((m) => m.message).join('\n')}>{i + 1}</div>
		{/each}
	</div>
	<textarea
		{id}
		bind:this={ta}
		bind:value
		{placeholder}
		aria-label={label}
		spellcheck="false"
		autocomplete="off"
		autocapitalize="off"
		wrap="off"
		onkeydown={keydown}
		onblur={() => (tabMoves = false)}
		onscroll={() => gutter && ta && (gutter.scrollTop = ta.scrollTop)}
	></textarea>
</div>

<style>
	.editor {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface);
		height: calc(var(--rows) * 1.5em + 1rem);
		font-family: var(--mono, ui-monospace, SFMono-Regular, Menlo, monospace);
		font-size: 0.8125rem;
		line-height: 1.5;
		overflow: hidden;
	}
	.editor:focus-within {
		border-color: var(--accent);
		outline: 2px solid color-mix(in oklab, var(--accent) 35%, transparent);
	}
	.gutter {
		overflow: hidden;
		padding: 0.5rem 0;
		background: var(--surface-2);
		color: var(--text-muted);
		text-align: right;
		user-select: none;
		border-right: 1px solid var(--border);
	}
	.ln {
		padding: 0 0.5rem 0 0.75rem;
		min-width: 2.5rem;
		box-sizing: border-box;
	}
	.ln.error {
		background: color-mix(in oklab, var(--critical) 22%, transparent);
		color: var(--critical-text);
		font-weight: 600;
	}
	.ln.warning {
		background: color-mix(in oklab, var(--warning) 22%, transparent);
		color: var(--text);
		font-weight: 600;
	}
	.ln.info {
		background: var(--accent-soft);
	}
	textarea {
		all: unset;
		box-sizing: border-box;
		width: 100%;
		height: 100%;
		padding: 0.5rem 0.75rem;
		white-space: pre;
		overflow: auto;
		tab-size: 2;
		color: var(--text);
	}
	textarea::placeholder {
		color: var(--text-muted);
	}
</style>
