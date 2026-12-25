<script lang="ts" module>
	export interface Column<T> {
		key: string;
		label: string;
		/** Sort value; column is sortable when set. */
		sort?: (row: T) => string | number;
		align?: 'left' | 'right';
		/** Shown as the card title in the stacked (mobile) layout. */
		primary?: boolean;
		/** Action column: rendered full width at the bottom of a card. */
		actions?: boolean;
		/** Hide the label in the stacked layout. */
		hideLabel?: boolean;
	}
</script>

<script lang="ts" generics="T">
	import { untrack, type Snippet } from 'svelte';
	import { applyFilters, filterOptions, loadState, saveState, type TableFilter } from '../table';
	import Icon from './Icon.svelte';

	let {
		rows,
		columns,
		cell,
		key,
		search,
		filters = [],
		persist,
		empty = 'Nothing here yet.',
		caption,
		selectable = false,
		selected = $bindable([]),
		toolbar
	}: {
		rows: T[];
		columns: Column<T>[];
		cell: Snippet<[T, Column<T>]>;
		key: (row: T) => string;
		/** Enables the filter box; returns the searchable text of a row. */
		search?: (row: T) => string;
		/** Drop-down filters shown in the toolbar. */
		filters?: TableFilter<T>[];
		/** Remember search, filters and sorting in the browser under this id. */
		persist?: string;
		empty?: string;
		caption?: string;
		/** Adds a checkbox per row; the keys of checked rows are in `selected`. */
		selectable?: boolean;
		selected?: string[];
		/** Extra controls in the toolbar, e.g. actions for the selected rows. */
		toolbar?: Snippet;
	} = $props();

	const saved = untrack(() => loadState(persist));
	let query = $state(saved.query);
	let sortKey = $state(saved.sortKey);
	let sortDir = $state(saved.sortDir);
	let chosen = $state(saved.filters);

	$effect(() => {
		if (persist) saveState(persist, { query, sortKey, sortDir, filters: chosen });
	});

	const filtering = $derived(!!query.trim() || filters.some((f) => chosen[f.key]));
	function clearFilters() {
		query = '';
		chosen = {};
	}

	const view = $derived.by(() => {
		let r = applyFilters(rows, filters, chosen);
		const q = query.trim().toLowerCase();
		if (q && search) r = r.filter((x) => search(x).toLowerCase().includes(q));
		const col = columns.find((c) => c.key === sortKey);
		if (col?.sort) {
			const f = col.sort;
			r = [...r].sort((a, b) => {
				const va = f(a),
					vb = f(b);
				return (va < vb ? -1 : va > vb ? 1 : 0) * sortDir;
			});
		}
		return r;
	});

	const visibleKeys = $derived(view.map(key));
	const allChecked = $derived(visibleKeys.length > 0 && visibleKeys.every((k) => selected.includes(k)));
	const someChecked = $derived(!allChecked && visibleKeys.some((k) => selected.includes(k)));

	function toggleRow(k: string) {
		selected = selected.includes(k) ? selected.filter((x) => x !== k) : [...selected, k];
	}
	function toggleAll() {
		selected = allChecked ? selected.filter((k) => !visibleKeys.includes(k)) : [...new Set([...selected, ...visibleKeys])];
	}
	// Forget selected rows that no longer exist.
	$effect(() => {
		const keys = new Set(rows.map(key));
		if (selected.some((k) => !keys.has(k))) selected = selected.filter((k) => keys.has(k));
	});

	function toggleSort(c: Column<T>) {
		if (!c.sort) return;
		// Ascending, descending, then back to the table's own order.
		if (sortKey === c.key && sortDir === -1) {
			sortKey = null;
			sortDir = 1;
		} else if (sortKey === c.key) sortDir = -1;
		else {
			sortKey = c.key;
			sortDir = 1;
		}
	}
</script>

<div class="dt">
	{#if search || filters.length || toolbar}
		<div class="toolbar">
			{#if search}
				<label class="search">
					<span class="sr-only">Filter</span>
					<input class="input" type="search" placeholder="Filter…" bind:value={query} />
				</label>
			{/if}
			{#each filters as f (f.key)}
				<label class="filter" class:on={!!chosen[f.key]}>
					<span>{f.label}</span>
					<select class="input" value={chosen[f.key] ?? ''} onchange={(e) => (chosen[f.key] = e.currentTarget.value)}>
						<option value="">All</option>
						{#each filterOptions(f, rows, chosen[f.key]) as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
					</select>
				</label>
			{/each}
			{#if search || filters.length}
				<span class="muted count" role="status">{view.length} of {rows.length}</span>
				{#if filtering}<button class="btn sm ghost" onclick={clearFilters}><Icon name="x" size={14} /> Clear filters</button>{/if}
			{/if}
			{#if toolbar}<div class="extra">{@render toolbar()}</div>{/if}
		</div>
	{/if}

	<table>
		{#if caption}<caption class="sr-only">{caption}</caption>{/if}
		<thead>
			<tr>
				{#if selectable}
					<th class="check">
						<input
							type="checkbox"
							aria-label="Select all"
							checked={allChecked}
							indeterminate={someChecked}
							disabled={!visibleKeys.length}
							onchange={toggleAll}
						/>
					</th>
				{/if}
				{#each columns as c (c.key)}
					<th
						scope="col"
						class:right={c.align === 'right'}
						aria-sort={sortKey === c.key ? (sortDir === 1 ? 'ascending' : 'descending') : undefined}
					>
						{#if c.sort}
							<button class="sort" onclick={() => toggleSort(c)}>
								{c.label}
								<span class="arrow" class:active={sortKey === c.key} class:desc={sortKey === c.key && sortDir === -1}>
									<Icon name="chevron-down" size={12} />
								</span>
							</button>
						{:else if c.actions}
							<span class="sr-only">{c.label}</span>
						{:else}
							{c.label}
						{/if}
					</th>
				{/each}
			</tr>
		</thead>
		<tbody>
			{#each view as row (key(row))}
				<tr class:selected={selectable && selected.includes(key(row))}>
					{#if selectable}
						<td class="check">
							<input type="checkbox" aria-label="Select" checked={selected.includes(key(row))} onchange={() => toggleRow(key(row))} />
						</td>
					{/if}
					{#each columns as c (c.key)}
						<td
							data-label={c.hideLabel || c.primary || c.actions ? undefined : c.label}
							class:right={c.align === 'right'}
							class:primary={c.primary}
							class:actions={c.actions}
						>
							{@render cell(row, c)}
						</td>
					{/each}
				</tr>
			{:else}
				<tr class="empty-row">
					<td colspan={columns.length + (selectable ? 1 : 0)}><div class="empty">{filtering && rows.length ? 'No matches.' : empty}</div></td>
				</tr>
			{/each}
		</tbody>
	</table>
</div>

<style>
	.dt {
		container-type: inline-size;
		width: 100%;
	}
	.toolbar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.6rem 0.75rem;
		padding: 0.75rem 1rem;
		border-bottom: 1px solid var(--border);
	}
	.search {
		flex: 1 1 10rem;
		max-width: 20rem;
	}
	.filter {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		font-size: 0.75rem;
		color: var(--text-muted);
	}
	.filter select {
		width: auto;
		max-width: 11rem;
	}
	.filter.on {
		color: var(--text);
	}
	.filter.on select {
		border-color: var(--accent);
		background: color-mix(in oklab, var(--accent) 14%, var(--surface));
	}
	.extra {
		margin-left: auto;
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
		align-items: center;
	}
	th.check,
	td.check {
		width: 2.5rem;
		padding-right: 0;
	}
	.check input {
		width: 1rem;
		height: 1rem;
		accent-color: var(--accent);
		cursor: pointer;
	}
	tr.selected {
		background: color-mix(in srgb, var(--accent) 8%, transparent);
	}
	.count {
		font-size: 0.75rem;
		white-space: nowrap;
	}
	table {
		width: 100%;
		border-collapse: collapse;
	}
	th,
	td {
		padding: 0.6rem 1rem;
		text-align: left;
		vertical-align: middle;
		border-bottom: 1px solid var(--border);
	}
	tbody tr:last-child td {
		border-bottom: 0;
	}
	th {
		font-size: 0.6875rem;
		font-weight: 600;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--text-muted);
		background: var(--surface-2);
		white-space: nowrap;
	}
	tbody tr:hover {
		background: var(--hover);
	}
	.right {
		text-align: right;
	}
	td.actions {
		text-align: right;
		white-space: nowrap;
	}
	.sort {
		all: unset;
		cursor: pointer;
		display: inline-flex;
		align-items: center;
		gap: 0.2rem;
	}
	.sort:focus-visible {
		outline: 2px solid var(--accent);
	}
	.arrow {
		opacity: 0.3;
		display: inline-flex;
		transition: transform 0.15s;
	}
	.arrow.active {
		opacity: 1;
	}
	.arrow.desc {
		transform: rotate(180deg);
	}

	/* Stacked "card" layout for narrow containers (phones, narrow cards). */
	@container (max-width: 640px) {
		.search {
			flex-basis: 100%;
			max-width: none;
		}
		.filter {
			flex: 1 1 40%;
			display: grid;
			gap: 0.2rem;
		}
		.filter select {
			width: 100%;
			max-width: none;
		}
		table,
		tbody,
		tr,
		td {
			display: block;
			width: 100%;
		}
		thead {
			display: none;
		}
		tbody tr {
			display: grid;
			grid-template-columns: 1fr 1fr;
			gap: 0.35rem 1rem;
			padding: 0.85rem 1rem;
			border-bottom: 1px solid var(--border);
		}
		tbody tr:last-child {
			border-bottom: 0;
		}
		td {
			padding: 0;
			border: 0;
			text-align: left !important;
			min-width: 0;
		}
		td[data-label]::before {
			content: attr(data-label);
			display: block;
			font-size: 0.6875rem;
			font-weight: 600;
			letter-spacing: 0.05em;
			text-transform: uppercase;
			color: var(--text-muted);
		}
		td.primary {
			grid-column: 1 / -1;
			font-size: 0.9375rem;
		}
		td.actions {
			grid-column: 1 / -1;
			white-space: normal;
			padding-top: 0.35rem;
		}
		tr.empty-row {
			display: block;
		}
		td.check {
			grid-column: 1 / -1;
			width: auto;
		}
	}
</style>
