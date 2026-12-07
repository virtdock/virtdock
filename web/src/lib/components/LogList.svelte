<script lang="ts">
	import type { LogEntry } from '../api';
	import { clock, dateTime } from '../format';
	import Icon from './Icon.svelte';

	let {
		entries,
		showNode = true,
		nodeName = (id: string) => id,
		empty = 'No log entries.'
	}: {
		entries: LogEntry[];
		showNode?: boolean;
		nodeName?: (id: string) => string;
		empty?: string;
	} = $props();

	const icons: Record<string, string> = { error: 'circle-x', warn: 'alert', info: 'info', debug: 'dots' };
</script>

<ul class="logs">
	{#each entries as e, i (`${e.id ?? 'j'}-${e.node ?? ''}-${e.time}-${i}`)}
		<li class="lvl-{e.level}">
			<span class="lvl" title={e.level}><Icon name={icons[e.level] ?? 'info'} size={14} label={e.level} /></span>
			<time datetime={e.time} title={dateTime(e.time)}>{clock(e.time, true)}</time>
			<span class="meta">
				{#if showNode && e.node}<span class="node">{nodeName(e.node)}</span>{/if}
				<span class="src">{e.source}</span>
			</span>
			<span class="msg">{e.message}</span>
		</li>
	{:else}
		<li class="empty">{empty}</li>
	{/each}
</ul>

<style>
	.logs {
		list-style: none;
		margin: 0;
		padding: 0;
		font-size: 0.8125rem;
	}
	li {
		display: grid;
		grid-template-columns: auto auto auto 1fr;
		align-items: baseline;
		gap: 0.6rem;
		padding: 0.45rem 1rem;
		border-bottom: 1px solid var(--border);
	}
	li:last-child {
		border-bottom: 0;
	}
	.lvl {
		align-self: center;
		display: inline-flex;
		color: var(--text-muted);
	}
	.lvl-error .lvl {
		color: var(--critical-text);
	}
	.lvl-warn .lvl {
		color: var(--warning);
	}
	:global([data-theme='light']) .lvl-warn .lvl {
		color: #9a6500;
	}
	time {
		color: var(--text-muted);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}
	.meta {
		display: inline-flex;
		gap: 0.35rem;
		white-space: nowrap;
	}
	.node {
		font-weight: 600;
	}
	.src {
		color: var(--text-muted);
	}
	.msg {
		overflow-wrap: anywhere;
		min-width: 0;
	}
	.empty {
		display: block;
		color: var(--text-muted);
		text-align: center;
		padding: 1.5rem;
	}
	@media (max-width: 640px) {
		li {
			grid-template-columns: auto auto 1fr;
		}
		.msg {
			grid-column: 1 / -1;
		}
	}
</style>
