import { describe, expect, it } from 'vitest';
import { applyFilters, emptyState, filterOptions, parseState, type TableFilter } from './table';

interface Row {
	node: string;
	cpu: number;
}
const rows: Row[] = [
	{ node: 'virt10', cpu: 5 },
	{ node: 'virt2', cpu: 60 },
	{ node: 'virt2', cpu: 90 }
];
const node: TableFilter<Row> = { key: 'node', label: 'Node', value: (r) => r.node };
const cpu: TableFilter<Row> = { key: 'cpu', label: 'CPU', options: [{ value: 'high', label: '50% or more', test: (r) => r.cpu >= 50 }] };

describe('saved table state', () => {
	it('survives a round trip', () => {
		const s = { query: 'web', sortKey: 'cpu', sortDir: -1 as const, filters: { node: 'virt2' } };
		expect(parseState(JSON.stringify(s))).toEqual(s);
	});

	it.each([null, '', '{broken', '[]', '42', '{"query":1,"sortDir":7,"filters":{"node":3}}'])('falls back to defaults for %s', (raw) => {
		expect(parseState(raw)).toEqual(emptyState());
	});
});

describe('table filters', () => {
	it('lists distinct values in natural order', () => {
		expect(filterOptions(node, rows).map((o) => o.value)).toEqual(['virt2', 'virt10']);
	});

	it('keeps a chosen value that no row has', () => {
		expect(filterOptions(node, rows, 'gone').map((o) => o.value)).toContain('gone');
		expect(applyFilters(rows, [node], { node: 'gone' })).toEqual([]);
	});

	it('combines filters', () => {
		expect(applyFilters(rows, [node, cpu], { node: 'virt2', cpu: 'high' })).toHaveLength(2);
		expect(applyFilters(rows, [node, cpu], { node: 'virt10', cpu: 'high' })).toHaveLength(0);
	});

	it('ignores unknown filters and options', () => {
		expect(applyFilters(rows, [cpu], { cpu: 'nope', other: 'x' })).toEqual(rows);
	});
});
