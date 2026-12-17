<script lang="ts">
	import { untrack } from 'svelte';
	import { cloudInitApi, type CloudInitIssue, type CloudInitResult, type CloudInitSimple, type CloudInitSpec } from '#lib/api.ts';
	import CodeEditor from '#lib/components/CodeEditor.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { defaultShell, defaultUser, docsURL, remembered, snippets, starter } from './cloudinit.ts';

	// The create wizard's first-boot setup. Two ways in, for two kinds of
	// people: a form that writes cloud-config for you, and the cloud-config
	// itself, checked against cloud-init's schema as you type.
	let {
		spec = $bindable(),
		error = $bindable(''),
		vmName,
		presetId,
		hasNic,
		guestAgent
	}: { spec: CloudInitSpec; error?: string; vmName: string; presetId: string; hasNic: boolean; guestAgent: boolean } = $props();

	const talos = $derived(presetId === 'talos');
	const mem = remembered();

	// ---- simple ----
	let hostname = $state('');
	// The distribution's usual login, until someone types their own.
	let userEdited = !!mem.user;
	let user = $state(untrack(() => mem.user || defaultUser(presetId)));
	$effect(() => {
		const d = defaultUser(presetId);
		if (!userEdited) user = d;
	});
	let keys = $state((mem.sshKeys ?? []).join('\n'));
	let password = $state('');
	let showPassword = $state(false);
	let sshPassword = $state(false);
	let timezone = $state(mem.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || '');
	let packages = $state('');
	let upgrade = $state(false);
	let agent = $state(untrack(() => guestAgent));
	let commands = $state('');
	let netMode = $state<'dhcp' | 'static'>('dhcp');
	let address = $state('');
	let gateway = $state('');
	let dns = $state('');

	const zones: string[] = (Intl as unknown as { supportedValuesOf?: (k: string) => string[] }).supportedValuesOf?.('timeZone') ?? [];
	const list = (s: string, sep: RegExp) => s.split(sep).map((x) => x.trim()).filter(Boolean);

	const simple = $derived<CloudInitSimple>({
		hostname: hostname.trim() || undefined,
		user: user.trim(),
		shell: defaultShell(presetId),
		sshKeys: list(keys, /\n/),
		password: password || undefined,
		sshPassword: sshPassword || undefined,
		timezone: timezone.trim() || undefined,
		packages: list(packages, /[\s,]+/),
		upgrade: upgrade || undefined,
		guestAgent: agent || undefined,
		commands: list(commands, /\n/),
		network: netMode === 'static' ? { address: address.trim(), gateway: gateway.trim() || undefined, dns: list(dns, /[\s,]+/) } : null
	});

	// ---- custom ----
	let userData = $state(spec.userData ?? '');
	let networkConfig = $state(spec.networkConfig ?? '');
	let showNetwork = $state(!!spec.networkConfig);
	let mode = $state<'simple' | 'custom'>(spec.mode ?? 'simple');
	$effect(() => {
		if (talos && mode === 'simple') mode = 'custom';
	});

	$effect(() => {
		spec = mode === 'simple' ? { mode, simple: $state.snapshot(simple) as CloudInitSimple } : { mode, userData, networkConfig };
	});

	// ---- checks, as you type ----
	let fields = $state<{ field: string; message: string }[]>([]);
	let preview = $state({ userData: '', networkConfig: '' });
	let udResult = $state<CloudInitResult | null>(null);
	let ncResult = $state<CloudInitResult | null>(null);
	let schemaVersion = $state('');
	let checking = $state(false);
	let checkErr = $state('');

	function debounce(fn: () => Promise<void>, ms: number) {
		const t = setTimeout(async () => {
			checking = true;
			try {
				await fn();
				checkErr = '';
			} catch (e) {
				checkErr = (e as Error).message;
			}
			checking = false;
		}, ms);
		return () => clearTimeout(t);
	}
	$effect(() => {
		if (mode !== 'simple') return;
		const s = $state.snapshot(simple) as CloudInitSimple;
		return debounce(async () => {
			const r = await cloudInitApi.render(s);
			fields = r.fields;
			preview = { userData: r.userData, networkConfig: r.networkConfig };
		}, 250);
	});
	$effect(() => {
		if (mode !== 'custom') return;
		const ud = userData,
			nc = networkConfig;
		return debounce(async () => {
			const r = await cloudInitApi.validate(ud, nc);
			udResult = r.userData;
			ncResult = r.networkConfig;
			schemaVersion = r.schemaVersion;
		}, 350);
	});

	const fieldErr = (f: string) => fields.filter((x) => x.field === f).map((x) => x.message).join('; ');
	// Under a field, a problem shows once you've left it: a red "required"
	// before you've typed anything only scolds. (The footer says why Next
	// is off either way.)
	let touched = $state<Record<string, boolean>>({});
	const shown = (f: string) => (touched[f] ? fieldErr(f) : '');
	function leave(e: FocusEvent) {
		const n = (e.target as HTMLElement | null)?.getAttribute?.('name');
		if (n) touched[n] = true;
	}
	const firstError = (r: CloudInitResult | null) => r?.issues.find((i) => i.severity === 'error');

	$effect(() => {
		if (mode === 'simple') {
			const f = fields[0];
			const labels: Record<string, string> = { hostname: 'Hostname', user: 'User name', sshKeys: 'SSH keys', password: 'Password', timezone: 'Time zone', packages: 'Packages', commands: 'Commands', 'network.address': 'Address', 'network.gateway': 'Gateway', 'network.dns': 'DNS servers' };
			error = netMode === 'static' && !hasNic ? 'A fixed address needs a network interface (add one under Network)' : f ? `${labels[f.field] ?? f.field}: ${f.message}` : '';
		} else {
			const u = firstError(udResult),
				n = firstError(ncResult);
			error = !userData.trim() && !talos ? 'Write the cloud-config, or switch to Simple' : u ? `${talos ? 'machine config' : 'user-data'}${u.line ? ` line ${u.line}` : ''}: ${u.message}` : n ? `network-config${n.line ? ` line ${n.line}` : ''}: ${n.message}` : '';
		}
	});

	// ---- switching ----
	function editAsYAML() {
		userData = preview.userData;
		networkConfig = preview.networkConfig;
		showNetwork = !!networkConfig;
		mode = 'custom';
	}
	function toCustom() {
		if (!userData.trim() && !talos) {
			userData = preview.userData || starter(vmName.replace(/[^A-Za-z0-9-]+/g, '-') || 'vm', user || defaultUser(presetId), list(keys, /\n/));
			networkConfig ||= preview.networkConfig;
			showNetwork = !!networkConfig;
		}
		mode = 'custom';
	}

	let udEditor = $state<CodeEditor>();
	let ncEditor = $state<CodeEditor>();
	function addSnippet(text: string) {
		let ud = userData.trimEnd();
		if (!/^#cloud-config/.test(ud)) ud = '#cloud-config\n' + ud;
		userData = ud + '\n\n' + text;
	}

	const networkExample = 'version: 2\nethernets:\n  primary:\n    match:\n      name: "e*"\n    dhcp4: true';

	const kindLabel: Record<string, string> = {
		'cloud-config': 'cloud-config',
		script: 'shell script',
		talos: 'Talos machine config',
		other: 'not checked',
		empty: 'empty',
		unknown: 'not recognised'
	};
	const counts = (r: CloudInitResult | null) => ({
		errors: r?.issues.filter((i) => i.severity === 'error').length ?? 0,
		warnings: r?.issues.filter((i) => i.severity === 'warning').length ?? 0
	});
	const icon = (i: CloudInitIssue) => (i.severity === 'error' ? 'circle-x' : i.severity === 'warning' ? 'alert' : 'info');
</script>

<p class="lead">
	{#if talos}
		Talos reads its <strong>machine config</strong> from a small disk virtdock attaches to the VM. Use the Talos <em>nocloud</em> image and paste <code>controlplane.yaml</code> or <code>worker.yaml</code> from <code>talosctl gen config</code>.
	{:else}
		<strong>cloud-init</strong> sets the VM up on its first boot: your account and SSH key, packages, commands. Debian, Ubuntu, Fedora and most other cloud images run it.
		Fill in the form, or write the <a href={docsURL} target="_blank" rel="noreferrer">cloud-config</a> yourself.
	{/if}
</p>

{#if !talos}
	<div class="seg" role="radiogroup" aria-label="How to set up the VM">
		<button type="button" role="radio" aria-checked={mode === 'simple'} class:on={mode === 'simple'} onclick={() => (mode = 'simple')}>Simple</button>
		<button type="button" role="radio" aria-checked={mode === 'custom'} class:on={mode === 'custom'} onclick={toCustom}>cloud-config (YAML)</button>
	</div>
{/if}

{#if mode === 'simple'}
	<div onfocusout={leave} role="group" aria-label="Simple settings">
	<div class="section-title">Account</div>
	<div class="form-grid">
		<label class="field">
			<span>User name</span>
			<input class="input mono" name="user" bind:value={user} oninput={() => (userEdited = true)} autocomplete="off" autocapitalize="off" spellcheck="false" aria-invalid={!!shown('user')} />
			{#if shown('user')}<small class="err">{shown('user')}</small>{:else}<small>Can use sudo without a password</small>{/if}
		</label>
		<label class="field">
			<span>Hostname <small>(optional)</small></span>
			<input class="input mono" name="hostname" bind:value={hostname} placeholder={vmName.replace(/[^A-Za-z0-9-]+/g, '-') || 'the VM name'} autocomplete="off" spellcheck="false" aria-invalid={!!shown('hostname')} />
			{#if shown('hostname')}<small class="err">{shown('hostname')}</small>{:else}<small>Defaults to the VM name</small>{/if}
		</label>
	</div>
	<label class="field">
		<span>SSH public keys <small>(one per line)</small></span>
		<textarea class="input mono keys" name="sshKeys" bind:value={keys} spellcheck="false" placeholder="ssh-ed25519 AAAAC3Nza... you@laptop" aria-invalid={!!shown('sshKeys')}></textarea>
		{#if shown('sshKeys')}<small class="err">{shown('sshKeys')}</small>{:else}<small>The contents of <code>~/.ssh/id_ed25519.pub</code> (or <code>id_rsa.pub</code>). virtdock remembers them for the next VM.</small>{/if}
	</label>
	<div class="form-grid">
		<label class="field">
			<span>Password <small>(optional)</small></span>
			<span class="pw">
				<input class="input" type={showPassword ? 'text' : 'password'} name="password" bind:value={password} autocomplete="new-password" aria-invalid={!!shown('password')} />
				<button type="button" class="btn sm ghost" onclick={() => (showPassword = !showPassword)} aria-pressed={showPassword}>{showPassword ? 'Hide' : 'Show'}</button>
			</span>
			{#if shown('password')}<small class="err">{shown('password')}</small>{:else}<small>For the console and sudo. Only a hash goes into the VM.</small>{/if}
		</label>
		<label class="field">
			<span>Time zone</span>
			<input class="input" name="timezone" bind:value={timezone} list="ci-zones" placeholder="UTC" aria-invalid={!!shown('timezone')} />
			<datalist id="ci-zones">{#each zones as z (z)}<option value={z}></option>{/each}</datalist>
			{#if shown('timezone')}<small class="err">{shown('timezone')}</small>{/if}
		</label>
	</div>
	<label class="check"><input type="checkbox" bind:checked={sshPassword} disabled={!password} /> <span>Allow logging in over SSH with the password <small class="muted">— off: SSH takes keys only, which is safer</small></span></label>

	<div class="section-title">Software</div>
	<label class="field">
		<span>Packages to install <small>(optional)</small></span>
		<input class="input mono" name="packages" bind:value={packages} placeholder="nginx curl htop" spellcheck="false" aria-invalid={!!shown('packages')} />
		{#if shown('packages')}<small class="err">{shown('packages')}</small>{:else}<small>Names from the distribution's repositories, separated by spaces</small>{/if}
	</label>
	<label class="check"><input type="checkbox" bind:checked={agent} /> <span>Install the QEMU guest agent <small class="muted">— shows the VM's IP addresses here, and shuts it down cleanly</small></span></label>
	<label class="check"><input type="checkbox" bind:checked={upgrade} /> <span>Update all packages on the first boot <small class="muted">— slower first boot</small></span></label>
	<label class="field">
		<span>Commands to run <small>(optional, one per line, as root at the end of the first boot)</small></span>
		<textarea class="input mono cmds" name="commands" bind:value={commands} spellcheck="false" placeholder="systemctl enable --now nginx" aria-invalid={!!shown('commands')}></textarea>
		{#if shown('commands')}<small class="err">{shown('commands')}</small>{/if}
	</label>

	<div class="section-title">Network</div>
	<div class="seg" role="radiogroup" aria-label="Address of the first interface">
		<button type="button" role="radio" aria-checked={netMode === 'dhcp'} class:on={netMode === 'dhcp'} onclick={() => (netMode = 'dhcp')}>Automatic (DHCP)</button>
		<button type="button" role="radio" aria-checked={netMode === 'static'} class:on={netMode === 'static'} onclick={() => (netMode = 'static')}>Fixed address</button>
	</div>
	{#if netMode === 'static'}
		<div class="form-grid net">
			<label class="field">
				<span>Address / prefix</span>
				<input class="input mono" name="network.address" bind:value={address} placeholder="192.168.1.50/24" aria-invalid={!!shown('network.address')} />
				{#if shown('network.address')}<small class="err">{shown('network.address')}</small>{/if}
			</label>
			<label class="field">
				<span>Gateway</span>
				<input class="input mono" name="network.gateway" bind:value={gateway} placeholder="192.168.1.1" aria-invalid={!!shown('network.gateway')} />
				{#if shown('network.gateway')}<small class="err">{shown('network.gateway')}</small>{/if}
			</label>
			<label class="field">
				<span>DNS servers</span>
				<input class="input mono" name="network.dns" bind:value={dns} placeholder="1.1.1.1 9.9.9.9" aria-invalid={!!shown('network.dns')} />
				{#if shown('network.dns')}<small class="err">{shown('network.dns')}</small>{/if}
			</label>
		</div>
		<p class="hint">For the first network interface. virtdock fixes its MAC address so the setting finds it.</p>
	{:else}
		<p class="hint">The first interface asks the network for an address, like most cloud images do anyway.</p>
	{/if}

	<details class="preview">
		<summary>The cloud-config this makes</summary>
		<pre class="mono">{preview.userData}{#if preview.networkConfig}{'\n# ---- network-config ----\n' + preview.networkConfig}{/if}</pre>
		<button type="button" class="btn sm" onclick={editAsYAML} disabled={!preview.userData}><Icon name="edit" size={14} /> Edit as YAML</button>
		<span class="muted small">Continue in the YAML editor from here, to add what the form doesn't have.</span>
	</details>
	</div>
{:else}
	<div class="toolbar ed-head">
		<label for="ci-userdata"><strong>{talos ? 'Machine config' : 'user-data'}</strong></label>
		{#if udResult}<span class="badge" class:info={udResult.kind === 'cloud-config' || udResult.kind === 'talos'}>{kindLabel[udResult.kind] ?? udResult.kind}</span>{/if}
		<span class="spacer"></span>
		{#if !talos}
			<details class="add">
				<summary class="btn sm"><Icon name="plus" size={14} /> Add example</summary>
				<div class="menu" role="menu">
					{#each snippets as s (s.label)}<button type="button" role="menuitem" onclick={(e) => { addSnippet(s.text); (e.currentTarget as HTMLElement).closest('details')?.removeAttribute('open'); }}>{s.label}</button>{/each}
				</div>
			</details>
		{/if}
	</div>
	<CodeEditor
		bind:this={udEditor}
		id="ci-userdata"
		bind:value={userData}
		label={talos ? 'Talos machine config' : 'user-data (cloud-config)'}
		marks={udResult?.issues ?? []}
		placeholder={talos ? '# Paste controlplane.yaml or worker.yaml from talosctl gen config' : '#cloud-config'}
		rows={18}
	/>
	{@render report(udResult, udEditor)}

	<details class="netcfg" bind:open={showNetwork}>
		<summary>network-config <small class="muted">(optional; without it the first interface uses DHCP)</small></summary>
		<CodeEditor
			bind:this={ncEditor}
			bind:value={networkConfig}
			label="network-config"
			marks={ncResult?.issues ?? []}
			placeholder={networkExample}
			rows={9}
		/>
		{#if networkConfig.trim()}{@render report(ncResult, ncEditor)}{/if}
	</details>
	{#if !talos}<p class="hint">Not sure where to start? The <a href={docsURL} target="_blank" rel="noreferrer">cloud-init examples</a>, or <button type="button" class="linkish" onclick={() => (mode = 'simple')}>the simple form</button> and then <em>Edit as YAML</em>.</p>{/if}
{/if}

{#if checkErr}<div class="alert warn" style="margin-top:.75rem"><Icon name="alert" /> <div>Couldn't check: {checkErr}</div></div>{/if}

{#snippet report(r: CloudInitResult | null, ed: CodeEditor | undefined)}
	<div class="report" aria-live="polite">
		{#if !r}
			<span class="muted small">{checking ? 'Checking…' : ''}</span>
		{:else}
			{@const c = counts(r)}
			{#if c.errors === 0 && c.warnings === 0 && (r.kind === 'cloud-config' || r.kind === 'network-v2' || r.kind === 'network-v1')}
				<div class="status ok"><Icon name="circle-check" size={16} /> Looks right to cloud-init {schemaVersion}'s schema{checking ? ' …' : ''}</div>
			{:else if c.errors || c.warnings}
				<div class="status" class:bad={c.errors > 0}>
					<Icon name={c.errors ? 'circle-x' : 'alert'} size={16} />
					{[c.errors && `${c.errors} error${c.errors > 1 ? 's' : ''}`, c.warnings && `${c.warnings} warning${c.warnings > 1 ? 's' : ''}`].filter(Boolean).join(', ')}
					{#if c.errors}<span class="muted small">— the VM can't be created until they're fixed</span>{/if}
				</div>
			{/if}
			{#if r.issues.length}
				<ul class="issues">
					{#each r.issues as i, n (n)}
						<li class={i.severity}>
							<Icon name={icon(i)} size={14} />
							{#if i.line}<button type="button" class="line" onclick={() => ed?.goto(i.line!, i.column)}>Line {i.line}</button>{/if}
							<span>{i.message}</span>
						</li>
					{/each}
				</ul>
			{/if}
		{/if}
	</div>
{/snippet}

<style>
	.lead {
		margin-top: 0;
	}
	.seg {
		margin-bottom: 0.5rem;
	}
	.err {
		color: var(--critical-text);
	}
	.keys {
		min-height: 4.5rem;
		font-size: 0.75rem;
	}
	.cmds {
		min-height: 3.5rem;
	}
	.pw {
		display: flex;
		gap: 0.35rem;
		align-items: center;
	}
	.pw .input {
		flex: 1;
	}
	.net {
		margin-top: 0.75rem;
	}
	.preview {
		margin-top: 1.25rem;
	}
	.preview summary,
	.netcfg summary {
		cursor: pointer;
		color: var(--text-muted);
	}
	.preview pre {
		max-height: 22rem;
		overflow: auto;
		font-size: 0.75rem;
		padding: 0.75rem;
		background: var(--surface-2);
		border-radius: var(--radius-sm);
	}
	.ed-head {
		align-items: center;
		gap: 0.5rem;
		margin: 0.75rem 0 0.4rem;
	}
	.spacer {
		flex: 1;
	}
	.add {
		position: relative;
	}
	.add summary {
		list-style: none;
	}
	.add summary::-webkit-details-marker {
		display: none;
	}
	.menu {
		position: absolute;
		right: 0;
		z-index: 5;
		margin-top: 0.25rem;
		min-width: 13rem;
		display: flex;
		flex-direction: column;
		padding: 0.25rem;
		background: var(--surface);
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		box-shadow: var(--shadow);
	}
	.menu button {
		all: unset;
		padding: 0.4rem 0.6rem;
		border-radius: var(--radius-sm);
		cursor: pointer;
	}
	.menu button:hover,
	.menu button:focus-visible {
		background: var(--accent-soft);
	}
	.report {
		margin-top: 0.5rem;
		min-height: 1.5rem;
	}
	.status {
		display: flex;
		align-items: center;
		gap: 0.4rem;
		font-weight: 500;
		color: var(--text);
	}
	.status.ok {
		color: var(--good-text);
	}
	.status.bad {
		color: var(--critical-text);
	}
	.issues {
		list-style: none;
		margin: 0.4rem 0 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		font-size: 0.8125rem;
	}
	.issues li {
		display: flex;
		align-items: baseline;
		gap: 0.4rem;
		padding: 0.3rem 0.5rem;
		border-radius: var(--radius-sm);
		border-left: 3px solid var(--border);
		background: var(--surface-2);
	}
	.issues li :global(svg) {
		flex-shrink: 0;
		align-self: center;
	}
	.issues li.error {
		border-left-color: var(--critical);
	}
	.issues li.warning {
		border-left-color: var(--warning);
	}
	.issues li.info {
		border-left-color: var(--accent);
	}
	.line,
	.linkish {
		all: unset;
		cursor: pointer;
		color: var(--accent);
		text-decoration: underline;
		white-space: nowrap;
		font-variant-numeric: tabular-nums;
	}
	.line:focus-visible,
	.linkish:focus-visible {
		outline: 2px solid var(--accent);
	}
	.netcfg {
		margin-top: 1rem;
	}
	.netcfg :global(.editor) {
		margin-top: 0.5rem;
	}
	.small {
		font-size: 0.75rem;
	}
</style>
