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
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';

	let {
		rows,
		columns,
		cell,
		key,
		search,
		empty = 'Nothing here yet.',
		caption
	}: {
		rows: T[];
		columns: Column<T>[];
		cell: Snippet<[T, Column<T>]>;
		key: (row: T) => string;
		/** Enables the filter box; returns the searchable text of a row. */
		search?: (row: T) => string;
		empty?: string;
		caption?: string;
	} = $props();

	let query = $state('');
	let sortKey = $state<string | null>(null);
	let sortDir = $state<1 | -1>(1);

	const view = $derived.by(() => {
		let r = rows;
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

	function toggleSort(c: Column<T>) {
		if (!c.sort) return;
		if (sortKey === c.key) sortDir = sortDir === 1 ? -1 : 1;
		else {
			sortKey = c.key;
			sortDir = 1;
		}
	}
</script>

<div class="dt">
	{#if search}
		<div class="toolbar">
			<label class="search">
				<span class="sr-only">Filter</span>
				<input class="input" type="search" placeholder="Filter…" bind:value={query} />
			</label>
			<span class="muted count">{view.length} of {rows.length}</span>
		</div>
	{/if}

	<table>
		{#if caption}<caption class="sr-only">{caption}</caption>{/if}
		<thead>
			<tr>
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
				<tr>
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
					<td colspan={columns.length}><div class="empty">{query ? 'No matches.' : empty}</div></td>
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
		align-items: center;
		gap: 0.75rem;
		padding: 0.75rem 1rem;
		border-bottom: 1px solid var(--border);
	}
	.search {
		flex: 1;
		max-width: 20rem;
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
	}
</style>
