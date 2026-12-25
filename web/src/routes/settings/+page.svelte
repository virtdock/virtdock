<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ROLES, type PlacementStatus, type PluginManifest, type Role, type SignInSetup, type User } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { session } from '#lib/stores/session.svelte.ts';
	import { theme } from '#lib/stores/theme.svelte.ts';
	import { attempt, succeeded } from '#lib/stores/toast.svelte.ts';
	import { listSchemes, type ModePref } from '#lib/themes.ts';

	const modes: { id: ModePref; label: string; icon: string }[] = [
		{ id: 'dark', label: 'Dark', icon: 'moon' },
		{ id: 'light', label: 'Light', icon: 'sun' },
		{ id: 'system', label: 'System', icon: 'settings' }
	];

	let version = $state('');
	let backendPlugins = $state<PluginManifest[]>([]);
	let placement = $state<PlacementStatus[] | null>(null);
	onMount(async () => {
		api.placement().then((p) => (placement = p), () => {});
		version = (await api.info().catch(() => ({ version: '?' }))).version;
		backendPlugins = await api.plugins().catch(() => []);
		if (session.can('admin')) await loadAdmin();
	});

	// Admin: user accounts and how sign-in is set up.
	const singleUser = $derived(session.config?.local === 'none');
	let users = $state<User[]>([]);
	let setup = $state<SignInSetup>();
	let removing = $state<User>();
	let removeOpen = $state(false);

	async function loadAdmin() {
		const [u, s] = await Promise.all([attempt(() => api.users()), attempt(() => api.signInSetup())]);
		users = u ?? [];
		setup = s;
	}

	async function changeRole(u: User, role: Role) {
		const r = await attempt(() => api.setRole(u.id, role), `${u.name} is now ${role}`);
		if (r) users = users.map((x) => (x.id === u.id ? r : x));
		else users = [...users]; // put the select back
	}

	async function signOutEverywhere(u: User) {
		await succeeded(() => api.signOutUser(u.id), `${u.name} was signed out everywhere`);
		if (u.id === session.user?.id) location.href = '/login';
	}

	async function remove() {
		const u = removing;
		removeOpen = false;
		if (u && (await succeeded(() => api.removeUser(u.id), `${u.name} was removed`))) {
			users = users.filter((x) => x.id !== u.id);
		}
	}

	const pendingCount = $derived(users.filter((u) => u.role === 'pending').length);

	function when(t?: string) {
		return t ? new Date(t).toLocaleString() : '—';
	}

	function list(v?: string[]) {
		return v?.length ? v.join(', ') : '';
	}
</script>

<svelte:head><title>Settings · virtdock</title></svelte:head>

<div class="page-header">
	<div>
		<div class="pretitle">Preferences</div>
		<h1>Settings</h1>
	</div>
</div>

<div class="grid">
	<section class="card lg-8">
		<div class="card-header"><Icon name="palette" /><h2 class="card-title">Appearance</h2></div>
		<div class="card-body">
			<div class="label">Mode</div>
			<div class="modes" role="radiogroup" aria-label="Colour mode">
				{#each modes as m (m.id)}
					<button role="radio" aria-checked={theme.mode === m.id} class:on={theme.mode === m.id} onclick={() => theme.set(m.id)}>
						<Icon name={m.icon} size={16} /> {m.label}
					</button>
				{/each}
			</div>

			<div class="label" style="margin-top:1.25rem">Colour scheme</div>
			<p class="muted hint">Each scheme has a dark and a light variant. Chart colours stay the same in every scheme so data keeps its meaning.</p>
			<div class="schemes" role="radiogroup" aria-label="Colour scheme">
				{#each listSchemes() as s (s.id)}
					{@const v = s[theme.resolved]}
					<button role="radio" aria-checked={theme.scheme === s.id} class="scheme" class:on={theme.scheme === s.id} onclick={() => theme.set(theme.mode, s.id)}>
						<span class="preview" style="background:{v.bg}">
							<span class="pv-side" style="background:{v.sidebarBg}"></span>
							<span class="pv-main" style="background-image:{v.backdrop ?? 'none'}">
								<span class="pv-card" style="background:{v.surface};border-color:{v.border}">
									<span class="pv-line" style="background:{v.accent}"></span>
									<span class="pv-line short" style="background:{v.muted}"></span>
								</span>
							</span>
						</span>
						<span class="sname">
							{#if theme.scheme === s.id}<Icon name="check" size={14} />{/if}
							{s.name}
						</span>
					</button>
				{/each}
			</div>
		</div>
	</section>

	<section class="card lg-4">
		<div class="card-header"><Icon name="user" /><h2 class="card-title">Account</h2></div>
		<dl class="kv">
			<dt>Name</dt><dd>{session.user?.name}</dd>
			<dt>Login</dt><dd>{session.user?.login}</dd>
			{#if session.user?.email}<dt>Email</dt><dd>{session.user.email}</dd>{/if}
			<dt>Provider</dt><dd>{session.user?.provider}</dd>
			<dt>Role</dt><dd><span class="badge">{session.user?.role}</span>{#if session.user?.configAdmin} <span class="muted">(from the config)</span>{/if}</dd>
			<dt>Auth mode</dt><dd>{session.config?.local === 'none' ? 'Single user (no login)' : session.config?.local === 'pam' ? 'Local accounts (PAM)' : 'OAuth only'}</dd>
		</dl>
	</section>

	{#if session.can('admin') && !singleUser}
		<section class="card">
			<div class="card-header">
				<Icon name="user" /><h2 class="card-title">Users</h2>
				{#if pendingCount}<span class="badge warn">{pendingCount} waiting for approval</span>{/if}
			</div>
			<p class="muted hint pad">
				New sign-ins wait as <strong>pending</strong> until an admin gives them a role. <strong>Viewers</strong> see
				everything, <strong>operators</strong> also run and change VMs, <strong>admins</strong> manage nodes, host
				networking, storage, terminals and users. Roles set by <code>adminUsers</code> / <code>adminGroups</code> in
				the config can only be changed there.
			</p>
			<div class="table-wrap">
				<table class="users">
					<thead><tr><th>User</th><th>Provider</th><th>Role</th><th>Last sign-in</th><th><span class="sr-only">Actions</span></th></tr></thead>
					<tbody>
						{#each users as u (u.id)}
							<tr class:pending={u.role === 'pending'}>
								<td>
									<strong>{u.name}</strong>{#if u.id === session.user?.id} <span class="badge">you</span>{/if}
									<div class="muted small">{u.login}{#if u.email && u.email !== u.login} · {u.email}{/if}</div>
								</td>
								<td>{u.provider}</td>
								<td>
									<select
										class="input"
										aria-label="Role of {u.name}"
										value={u.role}
										disabled={u.configAdmin}
										title={u.configAdmin ? 'Set by adminUsers / adminGroups in the config' : undefined}
										onchange={(e) => changeRole(u, e.currentTarget.value as Role)}
									>
										{#each ROLES as r (r)}<option value={r}>{r}</option>{/each}
									</select>
								</td>
								<td class="small">{when(u.lastLogin)}</td>
								<td class="actions">
									<button class="btn ghost sm" onclick={() => signOutEverywhere(u)} title="End all of this user's sessions">
										<Icon name="logout" size={14} /> Sign out
									</button>
									{#if u.id !== session.user?.id}
										<button class="btn ghost danger sm" onclick={() => ((removing = u), (removeOpen = true))} aria-label="Remove {u.name}">
											<Icon name="trash" size={14} />
										</button>
									{/if}
								</td>
							</tr>
						{:else}
							<tr><td colspan="5" class="muted">No users yet.</td></tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>
	{/if}

	{#if session.can('admin') && setup}
		<section class="card">
			<div class="card-header"><Icon name="key" /><h2 class="card-title">Sign-in</h2></div>
			<div class="card-body">
				<p class="muted hint">
					Sign-in is configured in the <code>auth</code> section of the config file; this is what virtdock is using.
					Register the callback URL with each provider.
					{#if !setup.baseURLFromConf}The URLs come from this request; set <code>baseURL</code> in the config if they look wrong.{/if}
				</p>
				<div class="providers">
					<div class="provider">
						<h3>Local accounts</h3>
						<dl class="kv tight">
							<dt>Mode</dt><dd>{setup.local.mode === 'pam' ? 'PAM (host accounts)' : setup.local.mode === 'none' ? 'Single user, no login' : 'Off'}</dd>
							{#if setup.local.mode === 'pam'}
								<dt>Allowed</dt><dd>{list(setup.local.allowedUsers) || list(setup.local.allowedGroups) ? [list(setup.local.allowedUsers), list(setup.local.allowedGroups) && 'groups: ' + list(setup.local.allowedGroups)].filter(Boolean).join('; ') : 'every host account'}</dd>
								<dt>Admins</dt><dd>{[list(setup.local.adminUsers), list(setup.local.adminGroups) && 'groups: ' + list(setup.local.adminGroups)].filter(Boolean).join('; ') || '—'}</dd>
								<dt>New users</dt><dd>{setup.local.defaultRole}</dd>
							{/if}
						</dl>
					</div>
					{#each setup.providers as p (p.id)}
						<div class="provider">
							<h3>{p.name} <span class="badge">{p.type}</span></h3>
							<dl class="kv tight">
								{#if p.issuer}<dt>Issuer</dt><dd class="mono">{p.issuer}</dd>{/if}
								<dt>Callback URL</dt>
								<dd class="mono">
									{p.callbackURL}
									<button class="btn ghost icon sm" aria-label="Copy callback URL" onclick={() => attempt(() => navigator.clipboard.writeText(p.callbackURL), 'Copied')}>
										<Icon name="copy" size={14} />
									</button>
								</dd>
								<dt>Allowed</dt>
								<dd>
									{#if p.allowAll}anyone who can sign in to {p.name}{:else}{[list(p.allowedUsers), list(p.allowedDomains) && 'domains: ' + list(p.allowedDomains), list(p.allowedGroups) && 'groups: ' + list(p.allowedGroups)].filter(Boolean).join('; ') || 'nobody'}{/if}
								</dd>
								<dt>Admins</dt><dd>{[list(p.adminUsers), list(p.adminGroups) && 'groups: ' + list(p.adminGroups)].filter(Boolean).join('; ') || '—'}</dd>
								<dt>New users</dt><dd>{p.defaultRole}</dd>
							</dl>
						</div>
					{/each}
				</div>
			</div>
		</section>
	{/if}

	<section class="card">
		<div class="card-header">
			<Icon name="placement" /><h2 class="card-title">Placement rules</h2>
			<a class="btn sm" href="/settings/placement" style="margin-left:auto">{session.can('operator') ? 'Manage rules' : 'Show rules'}</a>
		</div>
		<div class="card-body">
			<p class="muted" style="margin:0">
				{#if placement === null}
					Keep VMs that back each other up on different nodes.
				{:else if placement.length === 0}
					No rules yet. Keep VMs that back each other up (cluster members, a primary and its replica) on different nodes, so one node going down takes only one of them.
				{:else}
					{placement.length} rule{placement.length === 1 ? '' : 's'} keep{placement.length === 1 ? 's' : ''} {placement.reduce((n, r) => n + r.vms.length, 0)} VMs apart.
					{#if placement.some((r) => r.broken.length)}<strong class="warn-text">{placement.filter((r) => r.broken.length).length} broken right now.</strong>{:else}All of them hold.{/if}
				{/if}
			</p>
		</div>
	</section>

	<section class="card lg-8">
		<div class="card-header">
			<Icon name="plug" /><h2 class="card-title">Plugins</h2>
			{#if session.can('admin')}<a class="btn sm" href="/settings/plugins" style="margin-left:auto">Manage plugins</a>{/if}
		</div>
		<ul class="plugins">
			{#each backendPlugins.filter((p) => p.runtime) as p (p.id)}
				<li><strong>{p.name}</strong> <span class="muted">{p.version}</span> {#if p.description}<div class="muted">{p.description}</div>{/if}</li>
			{/each}
			{#each backendPlugins.filter((p) => !p.runtime) as p (p.id)}
				<li><strong>{p.name}</strong> <span class="badge">built in</span> <span class="muted">{p.version}</span> {#if p.description}<div class="muted">{p.description}</div>{/if}</li>
			{/each}
			{#if !backendPlugins.length}
				<li class="muted">No plugins installed.{#if session.can('admin')} <a href="/settings/plugins">Add one</a> to extend virtdock, for example with updates and rolling maintenance for your nodes.{/if}</li>
			{/if}
		</ul>
	</section>

	<section class="card lg-4">
		<div class="card-header"><Icon name="info" /><h2 class="card-title">About</h2></div>
		<div class="card-body">
			<p style="margin-top:0">virtdock <span class="badge">{version}</span></p>
			<p class="muted" style="margin-bottom:0">A web UI for libvirt hosts with multi-node management and migration.</p>
		</div>
	</section>
</div>

<Dialog bind:open={removeOpen} title="Remove {removing?.name}?">
	<p style="margin-top:0">
		This signs them out and forgets their role. If they can still sign in with their provider they come back as a new
		<strong>pending</strong> user.
	</p>
	{#snippet footer()}
		<button class="btn ghost" onclick={() => (removeOpen = false)}>Cancel</button>
		<button class="btn danger solid" onclick={remove}><Icon name="trash" size={14} /> Remove</button>
	{/snippet}
</Dialog>

<style>
	.warn-text {
		color: var(--warning-text, var(--warning));
	}
	.hint {
		margin: 0.15rem 0 0.75rem;
		font-size: 0.8125rem;
	}
	.modes {
		display: inline-flex;
		margin-top: 0.4rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		overflow: hidden;
	}
	.modes button {
		all: unset;
		cursor: pointer;
		display: inline-flex;
		align-items: center;
		gap: 0.4rem;
		padding: 0.5rem 1rem;
		min-height: 1.5rem;
	}
	.modes button + button {
		border-left: 1px solid var(--border);
	}
	.modes button.on {
		background: var(--accent-soft);
		color: var(--accent);
		font-weight: 600;
	}
	.modes button:focus-visible,
	.scheme:focus-visible {
		outline: 2px solid var(--accent);
		outline-offset: 2px;
	}
	.schemes {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(9rem, 1fr));
		gap: 0.75rem;
	}
	.scheme {
		all: unset;
		cursor: pointer;
		display: grid;
		gap: 0.4rem;
		padding: 0.4rem;
		border: 2px solid var(--border);
		border-radius: var(--radius);
	}
	.scheme.on {
		border-color: var(--accent);
	}
	.preview {
		display: flex;
		height: 4.5rem;
		border-radius: var(--radius-sm);
		overflow: hidden;
	}
	.pv-side {
		width: 25%;
	}
	.pv-main {
		flex: 1;
		padding: 0.5rem;
	}
	.pv-card {
		display: grid;
		gap: 0.3rem;
		padding: 0.4rem;
		border: 1px solid;
		border-radius: 4px;
	}
	.pv-line {
		height: 5px;
		border-radius: 3px;
	}
	.pv-line.short {
		width: 60%;
		opacity: 0.6;
	}
	.sname {
		display: flex;
		align-items: center;
		gap: 0.3rem;
		font-weight: 500;
		padding: 0 0.2rem;
	}
	.kv {
		display: grid;
		grid-template-columns: max-content 1fr;
		gap: 0.5rem 1rem;
		margin: 0;
		padding: 1rem;
	}
	dt {
		color: var(--text-muted);
	}
	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}
	.pad {
		padding: 0.75rem 1rem 0;
	}
	.table-wrap {
		overflow-x: auto;
	}
	.users {
		width: 100%;
		border-collapse: collapse;
	}
	.users th,
	.users td {
		text-align: left;
		padding: 0.55rem 1rem;
		border-bottom: 1px solid var(--border);
		vertical-align: middle;
	}
	.users th {
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--text-muted);
		text-transform: uppercase;
		letter-spacing: 0.03em;
	}
	.users tr:last-child td {
		border-bottom: 0;
	}
	.users tr.pending {
		background: var(--accent-soft);
	}
	.users select {
		min-width: 7rem;
	}
	.small {
		font-size: 0.8125rem;
	}
	.actions {
		text-align: right;
		white-space: nowrap;
	}
	.providers {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(20rem, 1fr));
		gap: 1rem;
	}
	.provider {
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
	}
	.provider h3 {
		margin: 0;
		padding: 0.6rem 1rem 0;
		font-size: 0.95rem;
	}
	.kv.tight {
		padding: 0.6rem 1rem 0.8rem;
		font-size: 0.875rem;
	}
	.plugins {
		list-style: none;
		margin: 0;
		padding: 0;
	}
	.plugins li {
		padding: 0.65rem 1rem;
		border-bottom: 1px solid var(--border);
	}
	.plugins li:last-child {
		border-bottom: 0;
	}
</style>
