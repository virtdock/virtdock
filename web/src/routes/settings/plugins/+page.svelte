<script lang="ts">
	import { onMount } from 'svelte';
	import { api, type PluginCatalogItem, type PluginStatus } from '#lib/api.ts';
	import DataTable, { type Column } from '#lib/components/DataTable.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';
	import { attempt, succeeded, toasts } from '#lib/stores/toast.svelte.ts';

	let plugins = $state<PluginStatus[]>([]);
	let loaded = $state(false);
	let error = $state('');
	let selected = $state<string[]>([]);
	let checking = $state(false);

	async function load() {
		try {
			plugins = await api.installedPlugins();
			error = '';
		} catch (e) {
			error = e instanceof Error ? e.message : String(e);
		}
		loaded = true;
	}
	onMount(() => {
		load();
	});

	// Follow installs, updates and restarts: on plugin events, and every few
	// seconds while something is busy or starting.
	$effect(() => {
		void live.pluginsRev;
		void live.jobs.filter((j) => j.kind.startsWith('plugin-') && j.status === 'running').length;
		load();
	});
	$effect(() => {
		const active = plugins.some((p) => p.busy || p.state === 'starting' || p.state === 'crashed');
		if (!active) return;
		const t = setInterval(load, 2000);
		return () => clearInterval(t);
	});

	const byId = (ids: string[]) => plugins.filter((p) => ids.includes(p.id));
	const sel = $derived(byId(selected));
	const selUpdatable = $derived(sel.filter((p) => p.updateAvailable && !p.dev && !p.busy));
	const selRemovable = $derived(sel.filter((p) => !p.dev && !p.busy));
	const updates = $derived(plugins.filter((p) => p.updateAvailable && !p.dev));

	async function checkUpdates() {
		checking = true;
		const r = await attempt(() => api.checkPluginUpdates());
		checking = false;
		if (!r) return;
		plugins = r;
		const n = r.filter((p) => p.updateAvailable).length;
		toasts.push('info', n ? `${n} update${n === 1 ? '' : 's'} available` : 'All plugins are up to date');
	}

	async function update(ids: string[]) {
		const ok = await succeeded(() => api.updatePlugins(ids), ids.length === 1 ? 'Updating…' : `Updating ${ids.length} plugins…`);
		if (ok) {
			selected = selected.filter((s) => !ids.includes(s));
			load();
		}
	}
	async function setEnabled(ids: string[], enabled: boolean) {
		if (await succeeded(() => api.enablePlugins(ids, enabled), enabled ? 'Enabled' : 'Disabled')) load();
	}
	async function restart(id: string) {
		if (await succeeded(() => api.restartPlugin(id), 'Restarting…')) load();
	}

	// ---- remove ----
	let removeIds = $state<string[]>([]);
	let removeOpen = $state(false);
	function askRemove(ids: string[]) {
		removeIds = ids;
		removeOpen = true;
	}
	async function remove() {
		const ids = removeIds;
		removeOpen = false;
		if (await succeeded(() => api.removePlugins(ids), ids.length === 1 ? 'Plugin removed' : `${ids.length} plugins removed`)) {
			selected = selected.filter((s) => !ids.includes(s));
			load();
		}
	}

	// ---- logs ----
	let logsFor = $state<PluginStatus | null>(null);
	let logsOpen = $state(false);
	let logLines = $state<string[]>([]);
	async function showLogs(p: PluginStatus) {
		logsFor = p;
		logLines = (await attempt(() => api.pluginLogs(p.id))) ?? [];
		logsOpen = true;
	}

	// ---- add ----
	let addOpen = $state(false);
	let catalog = $state<PluginCatalogItem[] | null>(null);
	let repo = $state('');
	let installing = $state<string | null>(null);
	async function openAdd() {
		addOpen = true;
		catalog = null;
		catalog = (await attempt(() => api.pluginCatalog())) ?? [];
	}
	async function install(source: string) {
		installing = source;
		const job = await attempt(() => api.installPlugin(source));
		installing = null;
		if (job) {
			toasts.push('info', `Installing ${source.replace('github.com/', '')}…`);
			addOpen = false;
			repo = '';
			load();
		}
	}

	const columns: Column<PluginStatus>[] = [
		{ key: 'name', label: 'Plugin', primary: true, sort: (p) => p.name.toLowerCase() },
		{ key: 'version', label: 'Version', sort: (p) => p.version },
		{ key: 'state', label: 'Status', sort: (p) => p.state },
		{ key: 'actions', label: 'Actions', actions: true }
	];

	const stateInfo: Record<string, { label: string; tone: string }> = {
		running: { label: 'Running', tone: 'good' },
		ready: { label: 'Active', tone: 'good' },
		starting: { label: 'Starting', tone: 'busy' },
		crashed: { label: 'Crashed', tone: 'bad' },
		failed: { label: 'Failed', tone: 'bad' },
		stopped: { label: 'Stopped', tone: 'off' },
		disabled: { label: 'Disabled', tone: 'off' }
	};
	const busyLabel: Record<string, string> = { installing: 'Installing…', updating: 'Updating…', removing: 'Removing…' };

	function initials(name: string) {
		return name
			.split(/[\s&-]+/)
			.filter(Boolean)
			.slice(0, 2)
			.map((w) => w[0]!.toUpperCase())
			.join('');
	}
	const shortSource = (s: string) => s.replace(/^github\.com\//, '').replace(/^dev:/, '');
</script>

<svelte:head><title>Plugins · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle"><a href="/settings">Settings</a></div>
		<h1>Plugins</h1>
	</div>
	{#if session.can('admin')}
		<div class="header-actions">
			<button class="btn" onclick={checkUpdates} disabled={checking || !plugins.length}>
				<Icon name="refresh" size={16} class={checking ? 'spin' : ''} /> Check for updates
			</button>
			<button class="btn primary" onclick={openAdd}><Icon name="plus" size={16} /> Add plugin</button>
		</div>
	{/if}
</div>

{#if !session.can('admin')}
	<div class="card empty">Only admins can manage plugins.</div>
{:else if error}
	<div class="alert" role="alert"><Icon name="alert" /> <div>{error}</div></div>
{:else}
	{#if updates.length}
		<div class="alert info updates">
			<Icon name="download" />
			<div class="grow">
				<strong>{updates.length === 1 ? '1 update' : `${updates.length} updates`} available</strong>
				<span class="muted">· {updates.map((p) => `${p.name} ${p.latest?.version}`).join(', ')}</span>
			</div>
			<button class="btn sm primary" onclick={() => update(updates.filter((p) => !p.busy).map((p) => p.id))}>Update all</button>
		</div>
	{/if}

	<div class="card">
		{#if loaded && !plugins.length}
			<div class="empty-state">
				<div class="empty-icon"><Icon name="plug" size={28} /></div>
				<h2>No plugins yet</h2>
				<p class="muted">Plugins add features to virtdock, such as keeping your nodes up to date. They are installed from GitHub releases and can be updated or removed here at any time.</p>
				<button class="btn primary" onclick={openAdd}><Icon name="plus" size={16} /> Browse plugins</button>
			</div>
		{:else}
			<DataTable rows={plugins} {columns} key={(p) => p.id} selectable bind:selected caption="Installed plugins" search={(p) => `${p.name} ${p.description ?? ''} ${p.source}`}>
				{#snippet toolbar()}
					{#if selected.length}
						<span class="muted sel-count">{selected.length} selected</span>
						<button class="btn sm primary" disabled={!selUpdatable.length} onclick={() => update(selUpdatable.map((p) => p.id))}>
							<Icon name="download" size={14} /> Update{selUpdatable.length ? ` ${selUpdatable.length}` : ''}
						</button>
						<button class="btn sm" onclick={() => setEnabled(selected, true)} disabled={sel.every((p) => p.enabled)}>Enable</button>
						<button class="btn sm" onclick={() => setEnabled(selected, false)} disabled={sel.every((p) => !p.enabled)}>Disable</button>
						<button class="btn sm danger" disabled={!selRemovable.length} onclick={() => askRemove(selRemovable.map((p) => p.id))}>
							<Icon name="trash" size={14} /> Remove{selRemovable.length ? ` ${selRemovable.length}` : ''}
						</button>
					{/if}
				{/snippet}
				{#snippet cell(p, c)}
					{#if c.key === 'name'}
						<div class="plugin">
							<div class="tile" aria-hidden="true">{initials(p.name)}</div>
							<div class="meta">
								<div class="title">
									<strong>{p.name}</strong>
									{#if p.dev}<span class="badge">dev</span>{/if}
								</div>
								{#if p.description}<div class="muted desc">{p.description}</div>{/if}
								<div class="muted source mono">
									{#if p.source.startsWith('github.com/')}
										<a href="https://{p.source}" target="_blank" rel="noreferrer">{shortSource(p.source)}</a>
									{:else}{shortSource(p.source)}{/if}
								</div>
							</div>
						</div>
					{:else if c.key === 'version'}
						<span class="mono">{p.version}</span>
						{#if p.updateAvailable}
							<a class="badge info newer" href={p.latest?.url} target="_blank" rel="noreferrer" title="What's new in {p.latest?.version}">
								<Icon name="download" size={12} />
								{p.latest?.version}
							</a>
						{/if}
					{:else if c.key === 'state'}
						{#if p.busy}
							<span class="state busy"><Icon name="loader" size={14} class="spin" /> {busyLabel[p.busy]}</span>
						{:else}
							{@const s = stateInfo[p.state] ?? { label: p.state, tone: 'off' }}
							<span class="state {s.tone}" title={p.detail}><span class="dot"></span>{s.label}</span>
							{#if p.detail && s.tone === 'bad'}<div class="muted detail">{p.detail}</div>{/if}
						{/if}
					{:else if c.key === 'actions'}
						<div class="row-actions">
							{#if p.updateAvailable && !p.busy}
								<button class="btn sm primary" onclick={() => update([p.id])}>Update</button>
							{/if}
							{#if p.hasBackend}
								<button class="btn sm ghost icon" title="Logs" aria-label="Logs of {p.name}" onclick={() => showLogs(p)}><Icon name="logs" size={16} /></button>
								<button class="btn sm ghost icon" title="Restart" aria-label="Restart {p.name}" disabled={!p.enabled || !!p.busy} onclick={() => restart(p.id)}><Icon name="reboot" size={16} /></button>
							{/if}
							<label class="switch" title={p.enabled ? 'Disable' : 'Enable'}>
								<input type="checkbox" checked={p.enabled} disabled={!!p.busy} onchange={(e) => setEnabled([p.id], e.currentTarget.checked)} />
								<span class="sr-only">Enabled</span>
							</label>
							{#if !p.dev}
								<button class="btn sm ghost icon danger" title="Remove" aria-label="Remove {p.name}" disabled={!!p.busy} onclick={() => askRemove([p.id])}><Icon name="trash" size={16} /></button>
							{/if}
						</div>
					{/if}
				{/snippet}
			</DataTable>
		{/if}
	</div>

	<p class="muted trust">
		<Icon name="shield" size={14} /> Plugins run with virtdock's own access to your nodes. Only install plugins you trust; virtdock only accepts sources allowed in the config
		(<code>plugins.allowedSources</code>) and verifies each download against its release checksums.
	</p>
{/if}

<Dialog bind:open={addOpen} title="Add a plugin">
	<div class="catalog">
		{#if catalog === null}
			<div class="muted loading"><Icon name="loader" size={16} class="spin" /> Looking up plugins…</div>
		{:else}
			{#each catalog as item (item.source)}
				<div class="cat-item">
					<div class="tile" aria-hidden="true">{initials(item.name)}</div>
					<div class="meta">
						<div class="title">
							<strong>{item.name}</strong>
							{#if item.official}<span class="badge info">official</span>{/if}
							{#if item.latest}<span class="badge mono">{item.latest.version}</span>{/if}
						</div>
						<p class="muted">{item.description}</p>
						<div class="muted source mono">{shortSource(item.source)}</div>
						{#if item.error && !item.installedId}<div class="cat-error">{item.error}</div>{/if}
						{#if !item.allowed}<div class="cat-error">Not in plugins.allowedSources</div>{/if}
					</div>
					<div class="cat-action">
						{#if item.installedId}
							<span class="badge"><Icon name="check" size={12} /> Installed</span>
						{:else}
							<button class="btn primary sm" disabled={!item.allowed || !item.latest || installing !== null} onclick={() => install(item.source)}>
								{#if installing === item.source}<Icon name="loader" size={14} class="spin" />{/if} Install
							</button>
						{/if}
					</div>
				</div>
			{:else}
				<p class="muted">No plugins in the catalog.</p>
			{/each}
		{/if}
	</div>
	<form class="from-repo" onsubmit={(e) => { e.preventDefault(); install(repo); }}>
		<label class="field">
			<span>From a GitHub repository</span>
			<input class="input mono" bind:value={repo} placeholder="owner/repository" autocomplete="off" />
			<small>The latest release is installed. It needs a package for this platform and a checksums.txt.</small>
		</label>
		<button class="btn" type="submit" disabled={!repo.trim() || installing !== null}>Install</button>
	</form>
</Dialog>

<Dialog bind:open={removeOpen} title={removeIds.length === 1 ? `Remove ${byId(removeIds)[0]?.name ?? 'plugin'}?` : `Remove ${removeIds.length} plugins?`}>
	<p>This stops {removeIds.length === 1 ? 'the plugin' : 'the plugins'} and deletes {removeIds.length === 1 ? 'its' : 'their'} files <strong>and data</strong>, such as history and settings.</p>
	{#if removeIds.length > 1}
		<ul class="remove-list">
			{#each byId(removeIds) as p (p.id)}<li>{p.name} <span class="muted mono">{p.version}</span></li>{/each}
		</ul>
	{/if}
	<p class="muted">To keep the data, disable {removeIds.length === 1 ? 'it' : 'them'} instead.</p>
	{#snippet footer()}
		<button class="btn" onclick={() => (removeOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={remove}><Icon name="trash" size={16} /> Remove</button>
	{/snippet}
</Dialog>

<Dialog bind:open={logsOpen} title="{logsFor?.name ?? ''} · logs">
	{#if logLines.length}
		<pre class="logs">{logLines.join('\n')}</pre>
	{:else}
		<p class="muted">Nothing logged yet.</p>
	{/if}
	{#snippet footer()}
		<button class="btn" onclick={() => logsFor && showLogs(logsFor)}><Icon name="refresh" size={16} /> Refresh</button>
		<button class="btn primary" onclick={() => (logsOpen = false)}>Close</button>
	{/snippet}
</Dialog>

<style>
	.header-actions {
		display: flex;
		gap: 0.5rem;
		flex-wrap: wrap;
	}
	.pretitle a {
		color: inherit;
	}
	.updates {
		align-items: center;
		margin-bottom: 1rem;
	}
	.grow {
		flex: 1;
	}
	.plugin,
	.cat-item {
		display: flex;
		gap: 0.85rem;
		align-items: flex-start;
	}
	.tile {
		flex: none;
		width: 2.5rem;
		height: 2.5rem;
		border-radius: 0.6rem;
		display: grid;
		place-items: center;
		font-weight: 700;
		font-size: 0.85rem;
		letter-spacing: 0.02em;
		color: var(--accent-fg);
		background: linear-gradient(135deg, var(--accent), color-mix(in oklab, var(--accent) 55%, var(--series-3)));
		box-shadow: 0 1px 2px rgb(0 0 0 / 0.15);
	}
	.meta {
		min-width: 0;
	}
	.title {
		display: flex;
		align-items: center;
		gap: 0.4rem;
		flex-wrap: wrap;
	}
	.desc {
		font-size: 0.8125rem;
		margin-top: 0.1rem;
		max-width: 42rem;
	}
	.source {
		font-size: 0.75rem;
		margin-top: 0.2rem;
	}
	.source a {
		color: inherit;
	}
	.newer {
		margin-left: 0.4rem;
		text-decoration: none;
	}
	.state {
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		font-size: 0.8125rem;
		white-space: nowrap;
	}
	.dot {
		width: 0.5rem;
		height: 0.5rem;
		border-radius: 50%;
		background: var(--text-muted);
	}
	.state.good .dot {
		background: var(--good);
		box-shadow: 0 0 0 3px color-mix(in oklab, var(--good) 25%, transparent);
	}
	.state.bad {
		color: var(--critical-text);
	}
	.state.bad .dot {
		background: var(--critical);
	}
	.state.busy {
		color: var(--accent);
	}
	.state.busy .dot {
		background: var(--accent);
	}
	.detail {
		font-size: 0.75rem;
		max-width: 18rem;
		white-space: normal;
	}
	.row-actions {
		display: inline-flex;
		align-items: center;
		gap: 0.25rem;
	}
	.btn.icon.danger {
		color: var(--critical-text);
	}
	.sel-count {
		font-size: 0.8125rem;
	}
	/* A small toggle switch built on a checkbox. */
	.switch {
		position: relative;
		display: inline-block;
		width: 2.1rem;
		height: 1.2rem;
		margin: 0 0.35rem;
		cursor: pointer;
	}
	.switch input {
		appearance: none;
		position: absolute;
		inset: 0;
		margin: 0;
		border-radius: 999px;
		background: var(--surface-2);
		border: 1px solid var(--border);
		cursor: pointer;
		transition: background 0.15s;
	}
	.switch input::after {
		content: '';
		position: absolute;
		top: 2px;
		left: 2px;
		width: calc(1.2rem - 6px);
		height: calc(1.2rem - 6px);
		border-radius: 50%;
		background: var(--text-muted);
		transition: transform 0.15s, background 0.15s;
	}
	.switch input:checked {
		background: var(--accent);
		border-color: var(--accent);
	}
	.switch input:checked::after {
		transform: translateX(0.9rem);
		background: var(--accent-fg);
	}
	.switch input:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: 2px;
	}
	.switch input:disabled {
		opacity: 0.5;
		cursor: default;
	}
	.empty-state {
		display: grid;
		justify-items: center;
		text-align: center;
		gap: 0.6rem;
		padding: 3rem 1.5rem;
	}
	.empty-state h2 {
		margin: 0;
		font-size: 1.1rem;
	}
	.empty-state p {
		max-width: 32rem;
		margin: 0 0 0.5rem;
	}
	.empty-icon {
		width: 3.5rem;
		height: 3.5rem;
		border-radius: 1rem;
		display: grid;
		place-items: center;
		color: var(--accent);
		background: var(--accent-soft);
	}
	.trust {
		display: flex;
		gap: 0.4rem;
		align-items: flex-start;
		font-size: 0.8125rem;
		margin-top: 1rem;
	}
	.catalog {
		display: grid;
		gap: 0.75rem;
		min-width: min(34rem, 80vw);
	}
	.cat-item {
		padding: 0.9rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface-2);
	}
	.cat-item .meta {
		flex: 1;
	}
	.cat-item p {
		margin: 0.2rem 0 0;
		font-size: 0.8125rem;
	}
	.cat-action {
		flex: none;
		align-self: center;
	}
	.cat-error {
		margin-top: 0.3rem;
		font-size: 0.75rem;
		color: var(--critical-text);
	}
	.loading {
		display: flex;
		gap: 0.5rem;
		align-items: center;
	}
	.from-repo {
		display: flex;
		gap: 0.5rem;
		align-items: flex-end;
		margin-top: 1.25rem;
		padding-top: 1rem;
		border-top: 1px solid var(--border);
	}
	.from-repo .field {
		flex: 1;
		margin: 0;
	}
	.from-repo .btn {
		margin-bottom: 1.4rem;
	}
	.remove-list {
		margin: 0.5rem 0;
	}
	.logs {
		max-height: 60vh;
		overflow: auto;
		font-family: var(--mono);
		font-size: 0.75rem;
		background: var(--surface-2);
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		padding: 0.75rem;
		white-space: pre-wrap;
		margin: 0;
	}
</style>
