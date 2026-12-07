<script lang="ts">
	import { api, hostApi, uploadImage, type Imported, type Job } from '../api';
	import { bytes } from '../format';
	import { live } from '../stores/live.svelte';
	import { toasts } from '../stores/toast.svelte';
	import Icon from './Icon.svelte';

	// Adds an image (ISO, disk image, compressed raw image) to a storage
	// pool: upload from this computer, or let virtdock download a URL.
	let {
		nodeId,
		pool,
		onimported
	}: { nodeId: string; pool: string; onimported?: (path: string) => void } = $props();

	const accept = '.iso,.img,.raw,.qcow2,.qcow,.vmdk,.vdi,.xz,.gz,.bz2,.zst';

	let fileInput = $state<HTMLInputElement>();
	let error = $state('');

	// ---- upload ----
	let upName = $state('');
	let upSize = $state(0);
	let upFrac = $state<number | null>(null);
	let abort: AbortController | null = null;

	async function pick(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		input.value = '';
		if (!file) return;
		error = '';
		try {
			// Fail fast (name taken, pool inactive) before sending gigabytes.
			await hostApi.importCheck(nodeId, pool, file.name);
		} catch (e) {
			error = (e as Error).message;
			return;
		}
		upName = file.name;
		upSize = file.size;
		upFrac = 0;
		abort = new AbortController();
		try {
			const imp: Imported = await uploadImage(nodeId, pool, file, (f) => (upFrac = f), abort.signal);
			toasts.push('success', `Uploaded ${imp.name} to ${pool}`);
			onimported?.(imp.path);
		} catch (e) {
			if ((e as Error).name !== 'AbortError') error = (e as Error).message;
		} finally {
			upFrac = null;
			abort = null;
		}
	}

	// Leaving the page would abort the upload.
	$effect(() => {
		if (upFrac === null) return;
		const warn = (e: BeforeUnloadEvent) => e.preventDefault();
		window.addEventListener('beforeunload', warn);
		return () => window.removeEventListener('beforeunload', warn);
	});

	// ---- download ----
	let dlOpen = $state(false);
	let url = $state('');
	let dlName = $state('');
	let jobId = $state('');
	let started = $state<Job | null>(null);
	let starting = $state(false);
	// The store learns about the job over SSE; until then use the response.
	const job = $derived(jobId ? (live.jobs.find((j) => j.id === jobId) ?? started ?? undefined) : undefined);
	const urlName = $derived.by(() => {
		try {
			return decodeURIComponent(new URL(url).pathname.split('/').pop() ?? '');
		} catch {
			return '';
		}
	});
	const urlOk = $derived(/^https?:\/\/\S+$/.test(url.trim()));

	async function download() {
		error = '';
		starting = true;
		try {
			const j = await hostApi.download(nodeId, pool, url.trim(), dlName.trim());
			started = j;
			jobId = j.id;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			starting = false;
		}
	}

	// Report the result once the job finishes (the store also toasts).
	$effect(() => {
		const j = job; // clearing jobId below recomputes `job`
		if (!j || j.status === 'running') return;
		if (j.status === 'done' && j.result) onimported?.(j.result);
		if (j.status === 'failed' && j.error !== 'cancelled') error = j.error ?? 'Download failed';
		jobId = '';
		started = null;
		if (j.status === 'done') {
			dlOpen = false;
			url = dlName = '';
		}
	});

	const pctText = (f: number) => `${Math.floor(f * 100)}%`;
</script>

<div class="import">
	{#if upFrac !== null}
		<div class="prog" role="status">
			<div class="row">
				<Icon name="upload" size={14} />
				<span class="mono name">{upName}</span>
				<span class="muted">{bytes(upFrac * upSize)} of {bytes(upSize)} · {pctText(upFrac)}</span>
				<span class="spacer"></span>
				<button type="button" class="btn sm ghost" onclick={() => abort?.abort()}>Cancel</button>
			</div>
			<div class="bar"><span style="width:{upFrac * 100}%"></span></div>
			<p class="hint">Keep this page open until the upload finishes.</p>
		</div>
	{:else if job}
		<div class="prog" role="status">
			<div class="row">
				<Icon name="download" size={14} />
				<span class="mono name">{job.title.replace(/^Download /, '')}</span>
				<span class="muted">
					{job.done ? bytes(job.done) : 'connecting…'}{job.total ? ` of ${bytes(job.total)} · ${pctText((job.done ?? 0) / job.total)}` : ''}
				</span>
				<span class="spacer"></span>
				<button type="button" class="btn sm ghost" onclick={() => api.cancelJob(job.id).catch(() => {})}>Cancel</button>
			</div>
			<div class="bar" class:indeterminate={!job.total}><span style="width:{job.total ? ((job.done ?? 0) / job.total) * 100 : 30}%"></span></div>
			<p class="hint">The download runs on the virtdock server and continues if you close this dialog.</p>
		</div>
	{:else}
		<div class="actions">
			<button type="button" class="btn sm" disabled={!pool} onclick={() => fileInput?.click()}><Icon name="upload" size={14} /> Upload file…</button>
			<button type="button" class="btn sm" class:on={dlOpen} disabled={!pool} onclick={() => (dlOpen = !dlOpen)}><Icon name="download" size={14} /> Download from URL…</button>
			<input bind:this={fileInput} type="file" {accept} hidden onchange={pick} />
		</div>
		{#if dlOpen}
			<div class="dl">
				<label class="field">
					<span>URL</span>
					<input class="input mono" bind:value={url} placeholder="https://boot.netboot.xyz/ipxe/netboot.xyz.iso" autocomplete="off" spellcheck="false" />
				</label>
				<label class="field">
					<span>Save as <small>(optional)</small></span>
					<input class="input mono" bind:value={dlName} placeholder={urlName || 'file name'} autocomplete="off" spellcheck="false" />
				</label>
				<div class="row">
					<span class="hint">Saved in pool <strong>{pool}</strong> for later use. .xz, .gz, .bz2 and .zst files are decompressed.</span>
					<span class="spacer"></span>
					<button type="button" class="btn sm primary" disabled={!urlOk || starting} onclick={download}><Icon name="download" size={14} /> Download</button>
				</div>
			</div>
		{/if}
	{/if}
	{#if error}<p class="hint err">{error}</p>{/if}
</div>

<style>
	.import {
		margin: 0.25rem 0 0.75rem;
	}
	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 0.5rem;
	}
	.btn.on {
		background: var(--accent-soft);
	}
	.dl {
		margin-top: 0.75rem;
		padding: 0.75rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
	}
	.row {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		flex-wrap: wrap;
		min-width: 0;
	}
	.row .hint {
		margin: 0;
	}
	.prog {
		padding: 0.6rem 0.75rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		font-size: 0.85rem;
	}
	.name {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		max-width: 100%;
	}
	.bar {
		height: 6px;
		margin-top: 0.5rem;
		border-radius: 3px;
		background: var(--surface-2);
		overflow: hidden;
	}
	.bar span {
		display: block;
		height: 100%;
		border-radius: 3px;
		background: var(--accent);
		transition: width 0.4s;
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
	.prog .hint {
		margin: 0.4rem 0 0;
	}
	.err {
		color: var(--critical-text);
	}
</style>
