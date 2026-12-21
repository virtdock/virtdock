// The XML editor's CodeMirror setup. XmlEditor.svelte imports this file
// lazily, so CodeMirror is downloaded only when someone opens an XML editor.

import { EditorState, type Extension } from '@codemirror/state';
import {
	EditorView,
	crosshairCursor,
	drawSelection,
	dropCursor,
	highlightActiveLine,
	highlightActiveLineGutter,
	highlightSpecialChars,
	keymap,
	lineNumbers,
	rectangularSelection
} from '@codemirror/view';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { bracketMatching, foldGutter, foldKeymap, HighlightStyle, indentOnInput, syntaxHighlighting } from '@codemirror/language';
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search';
import { linter, lintGutter, type Diagnostic } from '@codemirror/lint';
import { xml } from '@codemirror/lang-xml';
import { tags as t } from '@lezer/highlight';

/** Colours from the app's theme variables, so light and dark both work. */
const highlight = HighlightStyle.define([
	{ tag: t.tagName, color: 'var(--series-1)' },
	{ tag: t.attributeName, color: 'var(--series-2)' },
	{ tag: t.attributeValue, color: 'var(--series-3)' },
	{ tag: [t.comment, t.processingInstruction, t.documentMeta], color: 'var(--text-muted)', fontStyle: 'italic' },
	{ tag: [t.angleBracket, t.definitionOperator], color: 'var(--text-muted)' },
	{ tag: t.invalid, color: 'var(--critical-text)' }
]);

const theme = EditorView.theme({
	'&': { height: '100%', color: 'var(--text)', backgroundColor: 'var(--surface)', fontSize: '0.8125rem' },
	'&.cm-focused': { outline: 'none' },
	'.cm-scroller': { fontFamily: 'var(--mono, ui-monospace, SFMono-Regular, Menlo, monospace)', lineHeight: '1.5' },
	'.cm-content': { caretColor: 'var(--text)' },
	'.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--text)' },
	'&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection': {
		backgroundColor: 'color-mix(in oklab, var(--accent) 30%, transparent) !important'
	},
	'.cm-gutters': { backgroundColor: 'var(--surface-2)', color: 'var(--text-muted)', borderRight: '1px solid var(--border)' },
	'.cm-activeLine': { backgroundColor: 'var(--hover)' },
	'.cm-activeLineGutter': { backgroundColor: 'var(--hover)', color: 'var(--text)' },
	'.cm-foldPlaceholder': { backgroundColor: 'var(--accent-soft)', border: 'none', color: 'var(--text)', padding: '0 .4em' },
	'.cm-searchMatch': { backgroundColor: 'color-mix(in oklab, var(--warning) 30%, transparent)' },
	'.cm-searchMatch-selected': { backgroundColor: 'color-mix(in oklab, var(--warning) 60%, transparent)' },
	'.cm-selectionMatch': { backgroundColor: 'color-mix(in oklab, var(--accent) 18%, transparent)' },
	'.cm-matchingBracket, &.cm-focused .cm-matchingBracket': { backgroundColor: 'var(--accent-soft)', outline: '1px solid var(--accent)' },
	'.cm-panels': { backgroundColor: 'var(--surface-2)', color: 'var(--text)' },
	'.cm-panels.cm-panels-top': { borderBottom: '1px solid var(--border)' },
	'.cm-panel.cm-search input, .cm-panel.cm-search button': { font: 'inherit', fontSize: '0.8125rem' },
	'.cm-textfield': { backgroundColor: 'var(--surface)', color: 'var(--text)', border: '1px solid var(--border)', borderRadius: '4px' },
	'.cm-button': { backgroundImage: 'none', backgroundColor: 'var(--surface)', color: 'var(--text)', border: '1px solid var(--border)', borderRadius: '4px' },
	'.cm-tooltip': { backgroundColor: 'var(--surface-2)', color: 'var(--text)', border: '1px solid var(--border)' }
});

/**
 * Marks XML that isn't well-formed, with the browser's own parser, so a
 * typo shows before saving. (libvirt checks the rest when saving.)
 */
export function wellFormed(text: string): Diagnostic[] {
	if (!text.trim()) return [];
	const doc = new DOMParser().parseFromString(text, 'application/xml');
	const err = doc.querySelector('parsererror');
	if (!err) return [];
	const msg = (err.textContent ?? 'invalid XML').replace(/\s+/g, ' ').trim();
	// "error on line 12 at column 5" (Chrome, Safari) or "Line Number 12, Column 5" (Firefox).
	const m = /line(?: number)? (\d+),? at column (\d+)|line number (\d+), column (\d+)/i.exec(msg);
	const lines = text.split('\n');
	let from = 0;
	if (m) {
		const line = Math.min(Number(m[1] ?? m[3]), lines.length);
		const col = Number(m[2] ?? m[4]);
		for (let i = 0; i < line - 1; i++) from += lines[i].length + 1;
		from += Math.min(Math.max(col - 1, 0), lines[line - 1].length);
	}
	return [{ from, to: Math.min(from + 1, text.length), severity: 'error', message: msg.replace(/^.*?error on/i, 'Error on') }];
}

export type Options = {
	doc: string;
	readOnly: boolean;
	label: string;
	onChange: (text: string) => void;
};

/** Creates the editor in parent. */
export function createEditor(parent: HTMLElement, o: Options): EditorView {
	const extensions: Extension[] = [
		lineNumbers(),
		highlightActiveLineGutter(),
		highlightSpecialChars(),
		history(),
		foldGutter(),
		drawSelection(),
		dropCursor(),
		indentOnInput(),
		bracketMatching(),
		rectangularSelection(),
		crosshairCursor(),
		highlightActiveLine(),
		highlightSelectionMatches(),
		search({ top: true }),
		lintGutter(),
		linter((v) => wellFormed(v.state.doc.toString()), { delay: 400 }),
		// Tab indents; Esc, then Tab, moves focus on (CodeMirror's rule).
		keymap.of([...defaultKeymap, ...searchKeymap, ...historyKeymap, ...foldKeymap, indentWithTab]),
		xml(),
		syntaxHighlighting(highlight),
		theme,
		EditorState.tabSize.of(2),
		EditorState.readOnly.of(o.readOnly),
		EditorView.contentAttributes.of({ 'aria-label': o.label, spellcheck: 'false', autocapitalize: 'off' }),
		EditorView.updateListener.of((u) => {
			if (u.docChanged) o.onChange(u.state.doc.toString());
		})
	];
	return new EditorView({ parent, state: EditorState.create({ doc: o.doc, extensions }) });
}

/** Replaces the whole text (a reload or Discard), unless it's the same. */
export function setText(view: EditorView, text: string) {
	if (view.state.doc.toString() === text) return;
	view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
}
