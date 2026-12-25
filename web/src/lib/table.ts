// Filtering, sorting and remembered view state for DataTable. Kept free of
// Svelte so it can be unit tested.

export interface FilterOption<T> {
	value: string;
	label: string;
	test: (row: T) => boolean;
}

/** A drop-down filter: either fixed `options`, or one option per distinct `value` found in the rows. */
export type TableFilter<T> = { key: string; label: string } & (
	| { options: FilterOption<T>[] }
	| {
			value: (row: T) => string;
			/** Text shown for a value; the value itself by default. */
			text?: (row: T) => string;
	  }
);

export interface TableState {
	query: string;
	sortKey: string | null;
	sortDir: 1 | -1;
	/** Chosen option per filter key. */
	filters: Record<string, string>;
}

export const emptyState = (): TableState => ({ query: '', sortKey: null, sortDir: 1, filters: {} });

/** Reads saved state, dropping anything that doesn't have the expected shape. */
export function parseState(raw: string | null): TableState {
	const out = emptyState();
	let s: unknown;
	try {
		s = JSON.parse(raw ?? 'null');
	} catch {
		return out;
	}
	if (!s || typeof s !== 'object') return out;
	const v = s as Record<string, unknown>;
	if (typeof v.query === 'string') out.query = v.query;
	if (typeof v.sortKey === 'string') out.sortKey = v.sortKey;
	if (v.sortDir === -1) out.sortDir = -1;
	if (v.filters && typeof v.filters === 'object') {
		for (const [k, x] of Object.entries(v.filters)) if (typeof x === 'string' && x) out.filters[k] = x;
	}
	return out;
}

const storageKey = (id: string) => `virtdock.table.${id}`;

export function loadState(id?: string): TableState {
	if (!id) return emptyState();
	try {
		return parseState(localStorage.getItem(storageKey(id)));
	} catch {
		return emptyState(); // storage blocked
	}
}

export function saveState(id: string, s: TableState) {
	try {
		localStorage.setItem(storageKey(id), JSON.stringify(s));
	} catch {
		/* private mode */
	}
}

/** The choices of a filter. A chosen value that no row has right now (a node
 * that went offline, say) stays in the list so it can be seen and cleared. */
export function filterOptions<T>(f: TableFilter<T>, rows: T[], chosen = ''): { value: string; label: string }[] {
	if ('options' in f) return f.options;
	const seen = new Map<string, string>();
	for (const r of rows) seen.set(f.value(r), f.text?.(r) ?? f.value(r));
	if (chosen && !seen.has(chosen)) seen.set(chosen, chosen);
	return [...seen].map(([value, label]) => ({ value, label })).sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true }));
}

/** Rows matching every chosen filter. Unknown saved options are ignored. */
export function applyFilters<T>(rows: T[], filters: TableFilter<T>[], chosen: Record<string, string>): T[] {
	const tests: ((row: T) => boolean)[] = [];
	for (const f of filters) {
		const want = chosen[f.key];
		if (!want) continue;
		if ('options' in f) {
			const o = f.options.find((x) => x.value === want);
			if (o) tests.push(o.test);
		} else tests.push((r) => f.value(r) === want);
	}
	return tests.length ? rows.filter((r) => tests.every((t) => t(r))) : rows;
}
