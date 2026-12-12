<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, type NodeSetupToken, type NodeSummary } from '#lib/api.ts';
	import DataTable, { type Column } from '#lib/components/DataTable.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import StatusBadge from '#lib/components/StatusBadge.svelte';
	import { bytes, pct } from '#lib/format.ts';
	import { localOnly, setupCommand } from '#lib/nodesetup.ts';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';

	let addOpen = $state(page.url.searchParams.has('add') && session.can('admin'));
	let form = $state({ name: '', uri: '', description: '', identityFile: '', migrationURI: '', autostartRetry: true });
	let saving = $state(false);
	let error = $state('');

	// "New machine": a one-time command that sets the machine up and adds it.
	let mode = $state<'setup' | 'manual'>('setup');
	let setup = $state<NodeSetupToken | null>(null);
	let setupError = $state('');
	let getting = $state(false);
	let copied = $state(false);
	let knownIds = $state<Set<string>>(new Set());
	let ownKey = $state('');
	const origin = typeof window === 'undefined' ? '' : window.location.origin;
	const command = $derived(setup ? setupCommand(setup, origin) : '');
	const unreachable = $derived(!!setup && !setup.baseURL && localOnly(origin));
	// The node the command added: the first one that wasn't there before.
	const enrolled = $derived(setup ? live.nodes.find((n) => !knownIds.has(n.id)) : undefined);

	async function getCommand() {
		getting = true;
		setupError = '';
		try {
			knownIds = new Set(live.nodes.map((n) => n.id));
			setup = await api.nodeSetupToken();
			copied = false;
		} catch (err) {
			setupError = (err as Error).message;
		}
		getting = false;
	}

	async function copy(text: string) {
		await navigator.clipboard?.writeText(text);
		copied = true;
		setTimeout(() => (copied = false), 2000);
	}

	$effect(() => {
		if (addOpen && mode === 'manual' && !ownKey) {
			api.sshKey().then((k) => (ownKey = k.publicKey), () => {});
		}
	});
	$effect(() => {
		// A fresh command each time the dialog opens: the old one may be used.
		if (!addOpen) setup = null;
	});

	$effect(() => {
		if (!addOpen && page.url.searchParams.has('add')) goto('/nodes', { replace: true });
	});

	async function add(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		error = '';
		try {
			const { autostartRetry, ...rest } = form;
			const n = await api.addNode({ ...rest, name: form.name || form.uri, ...(autostartRetry ? {} : { autostartRetry: false }) });
			addOpen = false;
			form = { name: '', uri: '', description: '', identityFile: '', migrationURI: '', autostartRetry: true };
			goto(`/nodes/${n.id}`);
		} catch (err) {
			error = (err as Error).message;
		}
		saving = false;
	}

	const columns: Column<NodeSummary>[] = [
		{ key: 'name', label: 'Node', primary: true, sort: (n) => n.name.toLowerCase() },
		{ key: 'status', label: 'Status', sort: (n) => n.status },
		{ key: 'uri', label: 'Connection' },
		{ key: 'hw', label: 'Hardware', sort: (n) => n.info?.cpus ?? 0 },
		{ key: 'load', label: 'CPU / Mem', sort: (n) => n.latest?.cpu ?? -1 },
		{ key: 'actions', label: 'Actions', actions: true }
	];
</script>

<svelte:head><title>Nodes · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle">Infrastructure</div>
		<h1>Nodes</h1>
	</div>
	{#if session.can('admin')}<button class="btn primary" onclick={() => (addOpen = true)}><Icon name="plus" size={16} /> Add node</button>{/if}
</div>

<div class="card">
	<DataTable rows={live.nodes} {columns} key={(n) => n.id} search={(n) => `${n.name} ${n.uri} ${n.info?.hostname ?? ''}`} caption="Nodes" empty="No nodes yet — add one to get started.">
		{#snippet cell(n, c)}
			{#if c.key === 'name'}
				<a href="/nodes/{n.id}" class="strong">{n.name}</a>
				{#if n.source === 'config'}<span class="badge" title="Defined in the config file">config</span>{/if}
				{#if n.description}<div class="muted small">{n.description}</div>{/if}
			{:else if c.key === 'status'}
				<StatusBadge status={n.status} />
				{#if n.error}<div class="err small" title={n.error}>{n.error}</div>{/if}
			{:else if c.key === 'uri'}
				<span class="mono small">{n.uri}</span>
			{:else if c.key === 'hw'}
				{n.info ? `${n.info.cpus} CPU · ${bytes(n.info.memoryBytes, 0)}` : '–'}
			{:else if c.key === 'load'}
				{n.latest ? `${pct(n.latest.cpu, 0)} / ${pct(n.latest.mem, 0)}` : '–'}
			{:else if c.key === 'actions'}
				<a class="btn sm" href="/nodes/{n.id}">Open <Icon name="chevron-right" size={14} /></a>
			{/if}
		{/snippet}
	</DataTable>
</div>

<Dialog bind:open={addOpen} title="Add node">
	<div class="modes" role="tablist" aria-label="How to add the node">
		<button role="tab" class="btn sm" class:primary={mode === 'setup'} aria-selected={mode === 'setup'} onclick={() => (mode = 'setup')}>
			<Icon name="terminal" size={14} /> Set up a new machine
		</button>
		<button role="tab" class="btn sm" class:primary={mode === 'manual'} aria-selected={mode === 'manual'} onclick={() => (mode = 'manual')}>
			<Icon name="link" size={14} /> Connect a host that's ready
		</button>
	</div>

	{#if mode === 'setup'}
		<p class="lead">
			One command on the new machine installs KVM and libvirt, creates a <code>virtdock</code> user with virtdock's SSH key, and adds the
			machine here. It works on Debian, Ubuntu, Fedora, RHEL, Rocky, Alma and Arch Linux (and derivatives such as CachyOS), asks before changing anything, and leaves a report of
			what's left to do (such as a bridge to the LAN).
		</p>
		{#if !setup}
			<button class="btn primary" onclick={getCommand} disabled={getting}><Icon name="key" size={16} /> Get the command</button>
			{#if setupError}<div class="alert">{setupError}</div>{/if}
		{:else}
			<div class="cmd">
				<code>{command}</code>
				<button class="btn sm" onclick={() => copy(command)} aria-label="Copy the command">
					<Icon name={copied ? 'check' : 'copy'} size={14} />
					{copied ? 'Copied' : 'Copy'}
				</button>
			</div>
			<p class="muted small">
				Paste it in a terminal on the new machine, as a user who can use <code>sudo</code>. Works once, until {new Date(setup.expires).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}.
			</p>
			{#if unreachable}
				<div class="alert">
					You opened virtdock as <code>{origin}</code>, which only works on this computer. Open virtdock by its network address (or set
					<code>baseURL</code> in the config) and get the command again.
				</div>
			{/if}
			{#if enrolled}
				<div class="done">
					<Icon name="circle-check" size={18} />
					<span><strong>{enrolled.name}</strong> was added.</span>
					<a class="btn sm primary" href="/nodes/{enrolled.id}" onclick={() => (addOpen = false)}>Open <Icon name="chevron-right" size={14} /></a>
				</div>
			{:else}
				<div class="waiting muted"><span class="spin"><Icon name="loader" size={16} /></span> Waiting for the machine… this takes a few minutes.</div>
			{/if}
		{/if}
	{:else}
		<form id="add-node" onsubmit={add}>
			<label class="field">
				<span>Connection URI</span>
				<input class="input" required bind:value={form.uri} placeholder="ssh://user@host, my-ssh-alias, local" autocapitalize="off" autocomplete="off" spellcheck="false" />
				<small>
					<code>ssh://user@host[:port]</code> or an alias from <code>~/.ssh/config</code> ·
					<code>qemu+ssh://host/system</code> · <code>local</code> · <code>tcp://host:16509</code> · <code>mock://demo</code>
				</small>
			</label>
			<label class="field">
				<span>Name</span>
				<input class="input" bind:value={form.name} placeholder="Defaults to the URI" />
			</label>
			<label class="field">
				<span>Description <small>(optional)</small></span>
				<input class="input" bind:value={form.description} />
			</label>
			<details>
				<summary class="muted">Advanced</summary>
				<label class="field" style="margin-top:.75rem">
					<span>SSH identity file</span>
					<input class="input" bind:value={form.identityFile} placeholder="~/.ssh/id_ed25519" />
					<small>ssh-agent, default keys and virtdock's own key are tried automatically.</small>
				</label>
				<label class="field">
					<span>Migration URI</span>
					<input class="input" bind:value={form.migrationURI} placeholder="qemu+ssh://host/system" />
					<small>How other libvirt hosts reach this node when migrating VMs to it.</small>
				</label>
				<label class="check">
					<input type="checkbox" bind:checked={form.autostartRetry} />
					<span
						>Start VMs that didn't start at boot <small class="muted"
							>— when their storage (NFS) wasn't mounted yet, virtdock starts them once it is</small
						></span
					>
				</label>
			</details>
			{#if ownKey}
				<details>
					<summary class="muted">virtdock's SSH key</summary>
					<p class="muted small" style="margin:.5rem 0">
						Add this line to <code>~/.ssh/authorized_keys</code> of the user in the URI on the host, and virtdock can log in.
					</p>
					<div class="cmd">
						<code>{ownKey}</code>
						<button type="button" class="btn sm" onclick={() => copy(ownKey)} aria-label="Copy the key"><Icon name={copied ? 'check' : 'copy'} size={14} /></button>
					</div>
				</details>
			{/if}
			{#if error}<div class="alert">{error}</div>{/if}
		</form>
	{/if}
	{#snippet footer()}
		{#if mode === 'manual'}
			<button class="btn" onclick={() => (addOpen = false)}>Cancel</button>
			<button class="btn primary" form="add-node" type="submit" disabled={saving}>Add node</button>
		{:else}
			<button class="btn" onclick={() => (addOpen = false)}>{enrolled ? 'Close' : 'Cancel'}</button>
		{/if}
	{/snippet}
</Dialog>

<style>
	.strong {
		font-weight: 600;
		color: var(--text);
		margin-right: 0.35rem;
	}
	.small {
		font-size: 0.75rem;
	}
	.err {
		color: var(--critical-text);
		max-width: 22rem;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		margin-top: 0.2rem;
	}
	details {
		margin-bottom: 0.9rem;
	}
	.modes {
		display: flex;
		gap: 0.4rem;
		flex-wrap: wrap;
		margin-bottom: 1rem;
	}
	.lead {
		margin: 0 0 1rem;
		line-height: 1.5;
	}
	.cmd {
		display: flex;
		align-items: flex-start;
		gap: 0.5rem;
		padding: 0.6rem 0.7rem;
		background: var(--surface-2);
		border: 1px solid var(--border);
		border-radius: 6px;
	}
	.cmd code {
		flex: 1;
		font-size: 0.78rem;
		word-break: break-all;
		user-select: all;
	}
	.done,
	.waiting {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		margin-top: 1rem;
	}
	.done {
		color: var(--good-text);
	}
	.done a {
		margin-left: auto;
	}
	.waiting .spin {
		display: inline-flex;
	}
	summary {
		cursor: pointer;
	}
</style>
