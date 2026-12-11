<script lang="ts">
	import { api, type Job } from '../api';
	import { bytes, dateTime } from '../format';
	import { live } from '../stores/live.svelte';
	import { session } from '../stores/session.svelte';
	import { attempt } from '../stores/toast.svelte';
	import Icon from './Icon.svelte';

	/** One task with its progress: running, or finished with its outcome. */
	let { job, link = true }: { job: Job; link?: boolean } = $props();

	const running = $derived(job.status === 'running');
	const frac = $derived(job.total ? Math.min(1, (job.done ?? 0) / job.total) : undefined);
	const icon = $derived(job.kind === 'migrate' ? 'migrate' : job.kind === 'download' ? 'download' : 'activity');
	const nodeName = (id?: string) => (id ? (live.byId(id)?.name ?? id) : '');

	// The VM's page: on the target once a migration is done.
	const vmHref = $derived.by(() => {
		if (!link || !job.domain) return '';
		const at = job.kind === 'migrate' && job.status === 'done' && job.target ? job.target : job.node;
		return at ? `/nodes/${encodeURIComponent(at)}/vms/${encodeURIComponent(job.domain)}` : '';
	});

	// Elapsed time, ticking while the job runs.
	let now = $state(Date.now());
	$effect(() => {
		if (!running) return;
		const t = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(t);
	});
	const elapsed = $derived(Math.max(0, Math.round(((running ? now : new Date(job.finished ?? job.started).getTime()) - new Date(job.started).getTime()) / 1000)));
	function span(s: number) {
		if (s < 60) return `${s}s`;
		const m = Math.floor(s / 60);
		return m < 60 ? `${m}m ${s % 60}s` : `${Math.floor(m / 60)}h ${m % 60}m`;
	}

	let cancelling = $state(false);
	async function cancel() {
		cancelling = true;
		await attempt(() => api.cancelJob(job.id));
		cancelling = false;
	}
</script>

<div class="job" class:failed={job.status === 'failed'} class:done={job.status === 'done'}>
	<div class="head">
		<Icon name={icon} size={16} />
		<strong class="title">
			{#if vmHref}<a href={vmHref}>{job.title}</a>{:else}{job.title}{/if}
		</strong>
		<span class="spacer"></span>
		{#if running}
			<span class="state run"><Icon name="loader" size={14} class="spin" /> Running</span>
			{#if session.can('operator')}
				<button class="btn sm ghost" disabled={cancelling} onclick={cancel} title="Stop this task. A cancelled migration leaves the VM where it was.">Cancel</button>
			{/if}
		{:else if job.status === 'done'}
			<span class="state ok"><Icon name="circle-check" size={14} /> Done</span>
		{:else}
			<span class="state bad"><Icon name="circle-x" size={14} /> {job.error === 'cancelled' ? 'Cancelled' : 'Failed'}</span>
		{/if}
	</div>

	{#if running}
		<div class="bar" class:indeterminate={frac === undefined} role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow={frac !== undefined ? Math.round(frac * 100) : undefined} aria-label={job.title}>
			<span style="width:{frac !== undefined ? frac * 100 : 30}%"></span>
		</div>
		<div class="line">
			<span>{job.detail || 'Working…'}</span>
			<span class="spacer"></span>
			{#if frac !== undefined}<span class="num">{Math.round(frac * 100)}%{job.kind !== 'migrate' && job.total ? ` · ${bytes(job.done)} of ${bytes(job.total)}` : ''}</span>{/if}
		</div>
	{:else if job.status === 'failed' && job.error !== 'cancelled'}
		<div class="error">{job.error}</div>
		{#if job.detail}<div class="line muted">Stopped while: {job.detail}</div>{/if}
	{/if}

	<div class="meta muted">
		<span title={dateTime(job.started)}>{dateTime(job.started)}</span>
		<span>· {running ? 'running for' : 'took'} {span(elapsed)}</span>
		{#if job.user}<span>· by {job.user}</span>{/if}
		{#if job.kind === 'migrate' && job.target}<span>· {nodeName(job.node)} → {nodeName(job.target)}</span>{/if}
	</div>
</div>

<style>
	.job {
		padding: 0.85rem 1rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface);
	}
	.job.failed {
		border-color: color-mix(in oklab, var(--critical) 45%, var(--border));
	}
	.head,
	.line,
	.meta {
		display: flex;
		align-items: center;
		gap: 0.45rem;
		flex-wrap: wrap;
	}
	.title {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.state {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		font-size: 0.8125rem;
	}
	.state.ok {
		color: var(--good);
	}
	.state.bad {
		color: var(--critical-text, var(--critical));
	}
	.line {
		margin-top: 0.4rem;
		font-size: 0.875rem;
	}
	.num {
		font-variant-numeric: tabular-nums;
	}
	.error {
		margin-top: 0.4rem;
		font-size: 0.875rem;
		color: var(--critical-text, var(--critical));
		overflow-wrap: anywhere;
	}
	.meta {
		margin-top: 0.4rem;
		font-size: 0.75rem;
		gap: 0.3rem;
	}
	.bar {
		height: 6px;
		margin-top: 0.6rem;
		border-radius: 3px;
		background: var(--surface-2);
		overflow: hidden;
	}
	.bar span {
		display: block;
		height: 100%;
		border-radius: 3px;
		background: var(--accent);
		transition: width 0.6s;
	}
	.bar.indeterminate span {
		animation: slide 1.4s ease-in-out infinite;
	}
	@keyframes slide {
		from {
			transform: translateX(-100%);
		}
		to {
			transform: translateX(340%);
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.bar.indeterminate span {
			animation: none;
		}
	}
</style>
