<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, ApiError, vmApi, type VMDetail } from '#lib/api.ts';
	import CloneDialog from '#lib/components/CloneDialog.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import JobCard from '#lib/components/JobCard.svelte';
	import MigrateDialog from '#lib/components/MigrateDialog.svelte';
	import StatusBadge from '#lib/components/StatusBadge.svelte';
	import Tabs from '#lib/components/Tabs.svelte';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';
	import { attempt, toasts } from '#lib/stores/toast.svelte.ts';
	import { isRunning, osName } from '#lib/vm/util.ts';
	import VMOverview from '#lib/vm/VMOverview.svelte';
	import VMMetrics from '#lib/vm/VMMetrics.svelte';
	import VMConsole from '#lib/vm/VMConsole.svelte';
	import VMDisks from '#lib/vm/VMDisks.svelte';
	import VMNetwork from '#lib/vm/VMNetwork.svelte';
	import VMSnapshots from '#lib/vm/VMSnapshots.svelte';
	import VMShared from '#lib/vm/VMShared.svelte';
	import VMHostdevs from '#lib/vm/VMHostdevs.svelte';
	import VMSettings from '#lib/vm/VMSettings.svelte';

	const id = $derived(page.params.id ?? '');
	const name = $derived(page.params.name ?? '');
	const node = $derived(live.byId(id));
	// Tasks running on this VM right now, such as a migration to or from here.
	const vmJobs = $derived(live.jobs.filter((j) => j.status === 'running' && j.domain === name && (j.node === id || j.target === id)));

	let vm = $state<VMDetail | null>(null);
	let error = $state('');
	let gone = $state(false);
	// Where the VM went (after a migration), if another node has it.
	let movedTo = $state<{ id: string; name: string } | null>(null);

	async function reload() {
		try {
			vm = await vmApi.detail(id, name);
			error = '';
			gone = false;
			movedTo = null;
		} catch (e) {
			if (e instanceof ApiError && e.status === 404) {
				if (!gone) findElsewhere(vm?.uuid);
				gone = true;
				vm = null;
			}
			error = (e as Error).message;
		}
	}

	// Look the VM up on the other online nodes, by UUID when known.
	async function findElsewhere(uuid?: string, retry = true) {
		const others = live.nodes.filter((n) => n.id !== id && n.status === 'online');
		const hits = await Promise.all(
			others.map(async (n) => {
				const doms = await api.domains(n.id).catch(() => []);
				return doms.some((d) => (uuid ? d.uuid === uuid : d.name === name)) ? n : null;
			})
		);
		const n = hits.find(Boolean);
		movedTo = n ? { id: n.id, name: n.name } : null;
		// The target may register the VM a moment after the source drops it.
		if (!n && retry) setTimeout(() => gone && findElsewhere(uuid, false), 3000);
	}

	// Reload on navigation, on configuration events and periodically
	// (state, IP addresses and guest agent status change on their own).
	$effect(() => {
		void id;
		void name;
		vm = null;
		gone = false;
		movedTo = null;
		untrack(reload);
		const t = setInterval(() => !document.hidden && !gone && reload(), 5000);
		return () => clearInterval(t);
	});
	$effect(() => {
		if (live.domainRev[`${id}/${name}`]) untrack(reload);
	});
	// Lifecycle changes arrive as node updates: reload when the count of
	// running VMs on the node changes.
	$effect(() => {
		void node?.domains.running;
		untrack(() => vm && reload());
	});

	const allTabs = [
		{ id: 'overview', label: 'Overview', icon: 'activity' },
		{ id: 'metrics', label: 'Metrics', icon: 'cpu' },
		{ id: 'console', label: 'Console', icon: 'monitor' },
		{ id: 'disks', label: 'Disks', icon: 'disk' },
		{ id: 'network', label: 'Network', icon: 'network' },
		{ id: 'snapshots', label: 'Snapshots', icon: 'camera' },
		{ id: 'shared', label: 'Shared directories', icon: 'folder' },
		{ id: 'devices', label: 'Host devices', icon: 'usb' },
		{ id: 'settings', label: 'Settings', icon: 'edit' }
	];
	// Consoles are interactive, so viewers do not get one.
	const tabs = $derived(allTabs.filter((t) => t.id !== 'console' || session.can('operator')));
	const active = $derived(tabs.find((t) => t.id === page.url.searchParams.get('tab'))?.id ?? 'overview');

	// ---- lifecycle ----
	let busy = $state(false);
	let confirm = $state<{ action: string; label: string; text: string } | null>(null);
	let confirmOpen = $state(false);
	let migOpen = $state(false);
	let cloneOpen = $state(false);
	let delOpen = $state(false);
	let delStorage = $state(true);

	async function action(a: string, label: string, text?: string) {
		if (text && !confirmOpen) {
			confirm = { action: a, label, text };
			confirmOpen = true;
			return;
		}
		confirmOpen = false;
		busy = true;
		await attempt(() => api.domainAction(id, name, a), `${label}: ${name}`);
		busy = false;
		await reload();
	}

	async function remove() {
		delOpen = false;
		busy = true;
		try {
			const r = await vmApi.remove(id, name, delStorage);
			toasts.push('success', `Deleted ${name}`);
			for (const w of r?.warnings ?? []) toasts.push('error', w, 12000);
			goto(`/nodes/${encodeURIComponent(id)}?tab=vms`);
		} catch (e) {
			toasts.push('error', (e as Error).message, 9000);
		}
		busy = false;
	}

	// What "delete its disk images" removes: the disks, plus the cloud-init
	// seed CD made for this VM (never a shared install ISO).
	const ownedDisks = $derived(
		vm?.disks.filter(
			(d) => d.source && (d.device === 'disk' || (d.device === 'cdrom' && /.-cidata\.iso$/.test(d.source)))
		) ?? []
	);
</script>

<svelte:head><title>{name} · {node?.name ?? id} · virtdock</title></svelte:head>

<div class="page-header">
	<div class="title">
		<div class="pretitle">
			<a href="/nodes">Nodes</a> / <a href="/nodes/{encodeURIComponent(id)}?tab=vms">{node?.name ?? id}</a> / VM
		</div>
		<h1>{vm?.title || name}</h1>
		<div class="row sub">
			{#if vm}
				<StatusBadge status={vm.state} />
				{#if vm.title}<span class="muted mono">{name}</span>{/if}
				{#if vm.osName || vm.osinfo}<span class="muted">· {vm.osName || osName(vm.osinfo)}</span>{/if}
				{#if vm.autostart}<span class="badge">autostart</span>{/if}
				{#if !vm.persistent}<span class="badge">transient</span>{/if}
				{#if vm.pendingRestart}<span class="badge warn">restart needed</span>{/if}
			{/if}
		</div>
	</div>
	{#if vm && session.can('operator')}
		<div class="row actions">
			{#if vm.state === 'shutoff' || vm.state === 'crashed'}
				<button class="btn primary" disabled={busy} onclick={() => action('start', 'Start')}><Icon name="play" size={16} /> Start</button>
			{:else if vm.state === 'running'}
				<button class="btn" disabled={busy} onclick={() => action('shutdown', 'Shut down')}><Icon name="power" size={16} /> <span class="hide-sm">Shut down</span></button>
				<button class="btn" disabled={busy} aria-label="Reboot" onclick={() => action('reboot', 'Reboot')}><Icon name="reboot" size={16} /> <span class="hide-sm">Reboot</span></button>
				<button class="btn" disabled={busy} aria-label="Pause" onclick={() => action('suspend', 'Pause')}><Icon name="pause" size={16} /> <span class="hide-sm">Pause</span></button>
			{:else if vm.state === 'paused' || vm.state === 'pmsuspended'}
				<button class="btn primary" disabled={busy} onclick={() => action('resume', 'Resume')}><Icon name="play" size={16} /> Resume</button>
			{/if}
			{#if isRunning(vm.state) || vm.state === 'shutdown'}
				<button class="btn danger" disabled={busy} aria-label="Force off" onclick={() => action('forceoff', 'Force off', 'This is like pulling the power cord. Unsaved data in the VM may be lost.')}>
					<Icon name="forceoff" size={16} /> <span class="hide-sm">Force off</span>
				</button>
			{/if}
			{#if node}
				<button class="btn" aria-label="Migrate" disabled={node.status !== 'online'} onclick={() => (migOpen = true)}><Icon name="migrate" size={16} /> <span class="hide-sm">Migrate</span></button>
				<button class="btn" aria-label="Clone" disabled={node.status !== 'online'} onclick={() => (cloneOpen = true)}><Icon name="copy" size={16} /> <span class="hide-sm">Clone</span></button>
			{/if}
			<button class="btn ghost icon danger" aria-label="Delete VM" title="Delete VM" disabled={busy || isRunning(vm.state)} onclick={() => (delOpen = true)}><Icon name="trash" size={16} /></button>
		</div>
	{/if}
</div>

{#each vmJobs as job (job.id)}
	<div class="vm-job">
		<JobCard {job} link={false} />
		<a class="all-tasks" href="/tasks">All tasks and history <Icon name="chevron-right" size={14} /></a>
	</div>
{/each}

{#if vm?.pendingRestart}
	<div class="alert info" style="margin-bottom:1rem">
		<Icon name="info" />
		<div>
			Saved changes are waiting. They take effect after the VM is <strong>shut down and started again</strong> (a reboot from inside the guest is not enough).
			{#if vm.pendingChanges?.length}
				<ul class="pending">
					{#each vm.pendingChanges as c (c)}<li>{c}</li>{/each}
				</ul>
			{/if}
		</div>
	</div>
{/if}

{#if gone}
	<div class="card empty">
		{#if movedTo}
			<p>VM <code>{name}</code> is now on <strong>{movedTo.name}</strong>.</p>
			<a class="btn primary" href="/nodes/{encodeURIComponent(movedTo.id)}/vms/{encodeURIComponent(name)}"><Icon name="chevron-right" size={16} /> Open it on {movedTo.name}</a>
		{:else}
			<p>VM <code>{name}</code> does not exist on {node?.name ?? id} (any more).</p>
			<a href="/nodes/{encodeURIComponent(id)}?tab=vms">Back to the node</a>
		{/if}
	</div>
{:else if !vm}
	{#if error}<div class="alert">{error}</div>{:else}<div class="empty">Loading…</div>{/if}
{:else if node}
	<Tabs {tabs} {active} href={(t) => `?tab=${t}`} />
	{#if active === 'overview'}<VMOverview {node} {vm} {reload} />
	{:else if active === 'metrics'}<VMMetrics {node} {vm} {reload} />
	{:else if active === 'console'}<VMConsole {node} {vm} {reload} />
	{:else if active === 'disks'}<VMDisks {node} {vm} {reload} />
	{:else if active === 'network'}<VMNetwork {node} {vm} {reload} />
	{:else if active === 'snapshots'}<VMSnapshots {node} {vm} {reload} />
	{:else if active === 'shared'}<VMShared {node} {vm} {reload} />
	{:else if active === 'devices'}<VMHostdevs {node} {vm} {reload} />
	{:else if active === 'settings'}<VMSettings {node} {vm} {reload} />
	{/if}
{/if}

<Dialog bind:open={confirmOpen} title="{confirm?.label} {name}?">
	<p style="margin:0">{confirm?.text}</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (confirmOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={() => confirm && action(confirm.action, confirm.label)}>{confirm?.label}</button>
	{/snippet}
</Dialog>

<Dialog bind:open={delOpen} title="Delete {name}?">
	<p style="margin-top:0">The VM definition, its snapshots and UEFI variables are removed from <strong>{node?.name}</strong>.</p>
	{#if ownedDisks.length}
		<label class="check">
			<input type="checkbox" bind:checked={delStorage} />
			<span>Also delete its disk images
				<small class="muted">({ownedDisks.map((d) => d.source.split('/').pop()).join(', ')})</small></span>
		</label>
	{/if}
	{#snippet footer()}
		<button class="btn" onclick={() => (delOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={remove}><Icon name="trash" size={16} /> Delete</button>
	{/snippet}
</Dialog>

{#if node && vm}
	<MigrateDialog bind:open={migOpen} {node} {name} domState={vm.state} />
	<CloneDialog bind:open={cloneOpen} {node} {name} />
{/if}

<style>
	.vm-job {
		margin-bottom: 1rem;
	}
	.all-tasks {
		display: inline-flex;
		align-items: center;
		gap: 0.2rem;
		margin-top: 0.35rem;
		font-size: 0.8125rem;
	}
	.pending {
		margin: 0.35rem 0 0;
		padding-left: 1.1rem;
	}
	.title {
		min-width: 0;
	}
	h1 {
		overflow-wrap: anywhere;
	}
	.sub {
		margin-top: 0.4rem;
		font-size: 0.8125rem;
		flex-wrap: wrap;
	}
	@media (max-width: 640px) {
		.hide-sm {
			display: none;
		}
		.actions {
			width: 100%;
		}
	}
</style>
