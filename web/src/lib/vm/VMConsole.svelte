<script lang="ts">
	import { untrack } from 'svelte';
	import { vmApi } from '../api';
	import Icon from '../components/Icon.svelte';
	import Terminal from '../components/Terminal.svelte';
	import VncViewer from './VncViewer.svelte';
	import { isRunning, type VMProps } from './util';

	let { node, vm }: VMProps = $props();

	const vnc = $derived(vm.graphics.find((g) => g.type === 'vnc'));
	const spice = $derived(vm.graphics.find((g) => g.type === 'spice'));
	let mode = $state<'graphical' | 'serial' | 'spice'>('graphical');
	const vmName = $derived(vm.name);
	$effect.pre(() => {
		// Pick a sensible default once per VM.
		void vmName;
		untrack(() => (mode = vnc ? 'graphical' : vm.serial ? 'serial' : spice ? 'spice' : 'graphical'));
	});
	const up = $derived(isRunning(vm.state));
	const ep = $derived(node.endpoint);
	const connectURI = $derived(
		ep.kind === 'ssh' ? `qemu+ssh://${ep.user ? ep.user + '@' : ''}${ep.host}${ep.port && ep.port !== '22' ? ':' + ep.port : ''}/system` : ep.kind === 'tcp' ? `qemu+tcp://${ep.host}/system` : 'qemu:///system'
	);
	const viewerCmd = $derived(`virt-viewer --connect ${connectURI} ${vm.name}`);

	// ---- any VNC client ----
	const loopback = (a: string) => a === '' || a === 'localhost' || a.startsWith('127.') || a === '::1';
	const wildcard = (a: string) => a === '0.0.0.0' || a === '::';
	// The node as an SSH destination; virtdock's own account unless unknown.
	const sshUser = $derived(ep.kind === 'ssh' && ep.user ? ep.user : 'you');
	const sshHost = $derived(ep.kind === 'local' ? location.hostname : (ep.host ?? ''));
	const sshDest = $derived(`${sshUser}@${sshHost}`);
	const sshPort = $derived(ep.kind === 'ssh' && ep.port && ep.port !== '22' ? ` -p ${ep.port}` : '');
	const vncPort = $derived(vnc && vnc.port > 0 ? vnc.port : 0);
	// Local end of the tunnel: off 5900, which a Mac's own screen sharing may use.
	const localPort = $derived(vncPort && vncPort + 10000 <= 65535 ? vncPort + 10000 : 15900);
	const tunnel = $derived(vnc && loopback(vnc.listen));
	// Where a client connects: the tunnel's local end, or the node directly.
	const vncHost = $derived(!vnc ? '' : tunnel ? 'localhost' : wildcard(vnc.listen) ? (ep.host ?? location.hostname) : vnc.listen);
	const vncAt = $derived(tunnel ? localPort : vncPort);
	const hostPort = $derived(vncHost.includes(':') ? `[${vncHost}]:${vncAt}` : `${vncHost}:${vncAt}`);
	const tunnelCmd = $derived(`ssh -N -L ${localPort}:127.0.0.1:${vncPort} ${sshDest}${sshPort}`);
	const tigerCmd = $derived(`vncviewer ${vncHost.includes(':') ? `[${vncHost}]` : vncHost}::${vncAt}`);
	const viaCmd = $derived(`vncviewer -via ${sshDest} localhost::${vncPort}`);
	const macCmd = $derived(`open vnc://${hostPort}`);

	let copied = $state('');
	async function copy(text: string) {
		await navigator.clipboard?.writeText(text);
		copied = text;
		setTimeout(() => (copied = ''), 1500);
	}
</script>

<div class="filters" style="margin-bottom:1rem">
	<div class="seg" role="radiogroup" aria-label="Console type">
		<button role="radio" aria-checked={mode === 'graphical'} class:on={mode === 'graphical'} disabled={!vnc} onclick={() => (mode = 'graphical')}><Icon name="monitor" size={14} /> Graphical (VNC)</button>
		<button role="radio" aria-checked={mode === 'serial'} class:on={mode === 'serial'} disabled={!vm.serial} onclick={() => (mode = 'serial')}><Icon name="terminal" size={14} /> Serial</button>
		<button role="radio" aria-checked={mode === 'spice'} class:on={mode === 'spice'} onclick={() => (mode = 'spice')}><Icon name="external" size={14} /> Desktop viewer</button>
	</div>
</div>

{#snippet cmd(text: string)}
	<div class="cmd">
		<code class="mono">{text}</code>
		<button class="btn sm" onclick={() => copy(text)}><Icon name={copied === text ? 'check' : 'copy'} size={14} /> {copied === text ? 'Copied' : 'Copy'}</button>
	</div>
{/snippet}

{#if mode === 'spice'}
	<div class="card">
		<div class="card-body">
			<h3>virt-viewer</h3>
			<p>
				{#if spice}This VM uses <strong>SPICE</strong>, which browsers cannot display. {/if}Open the console in
				<a href="https://virt-manager.org/download" target="_blank" rel="noreferrer">virt-viewer</a> (Linux, Windows, macOS via Homebrew); it tunnels over SSH by itself:
			</p>
			{@render cmd(viewerCmd)}

			{#if vnc}
				<h3>Any VNC client</h3>
				{#if !vncPort}
					<p>The VNC port is assigned when the VM starts. Start it to see the commands for TigerVNC, Screen Sharing and other VNC clients.</p>
				{:else}
					{#if tunnel}
						<p>The display only listens on the node itself, so first open an SSH tunnel from your computer, and keep it running while you use the console:</p>
						{@render cmd(tunnelCmd)}
						<p>Then connect your VNC client to <code>{hostPort}</code>:</p>
					{:else}
						<p>
							The display listens on <code>{vnc.listen}</code>, so clients can connect to <code>{hostPort}</code> directly.
							<strong>VNC is not encrypted</strong>{vnc.password ? '' : ' and this display has no password'}: anyone on the network can watch and type.
						</p>
					{/if}
					<dl class="clients">
						<dt><a href="https://tigervnc.org" target="_blank" rel="noreferrer">TigerVNC</a> <span class="muted">macOS, Linux, Windows</span></dt>
						<dd>
							{@render cmd(tigerCmd)}
							<span class="hint">With the macOS app, enter <code>{hostPort.replace(/:(\d+)$/, '::$1')}</code> as the server.</span>
						</dd>
						{#if tunnel && !sshPort}
							<dt>TigerVNC, one step <span class="muted">Linux, macOS with Homebrew</span></dt>
							<dd>
								{@render cmd(viaCmd)}
								<span class="hint">Opens the SSH tunnel by itself; no separate <code>ssh</code> needed.</span>
							</dd>
						{/if}
						<dt>Screen Sharing <span class="muted">built into macOS</span></dt>
						<dd>
							{@render cmd(macCmd)}
							<span class="hint">Or Finder → Go → Connect to Server. Screen Sharing only connects to displays with a VNC password{vnc.password ? '' : '; this one has none, so use TigerVNC'}.</span>
						</dd>
						<dt>Other clients <span class="muted">Remmina, KRDC, RealVNC Viewer, TightVNC…</span></dt>
						<dd>Protocol VNC, server <code>{hostPort}</code>{vnc.password ? ', with the display password' : ', no password'}.</dd>
					</dl>
					{#if vnc.password}<p class="hint">The display password is in the VM's XML (Settings → XML, the <code>passwd</code> attribute of <code>&lt;graphics&gt;</code>).</p>{/if}
					{#if tunnel && ep.kind !== 'ssh'}<p class="hint">Replace <code>you</code> with your login on the node.</p>
					{:else if tunnel}<p class="hint">Without the key of <code>{sshUser}</code> on your computer, use your own login on the node instead of <code>{sshUser}</code>.</p>{/if}
				{/if}
			{/if}

			<p class="hint">Graphics: {vm.graphics.map((g) => `${g.type} on ${g.listen}:${g.port > 0 ? g.port : 'auto'}`).join(', ') || 'none configured'}.{#if !vnc} Add a VNC display under Settings → XML to use the browser console and VNC clients.{/if}</p>
		</div>
	</div>
{:else if !up}
	<div class="card empty">
		<Icon name="monitor" size={32} />
		<p>The VM is {vm.state}. Start it to use the console.</p>
	</div>
{:else if mode === 'graphical' && vnc}
	<div class="card" style="overflow:hidden">
		{#key vm.uuid + vnc.port}
			<VncViewer url={vmApi.wsURL(node.id, vm.name, 'vnc')} name={vm.name} />
		{/key}
	</div>
	<p class="hint">The display is proxied through virtdock{node.endpoint.kind === 'ssh' ? ' over the SSH connection' : ''}; the VNC port does not need to be reachable from your browser.</p>
{:else if mode === 'serial' && vm.serial}
	<div class="card" style="overflow:hidden">
		{#key vm.uuid}
			<Terminal url={vmApi.wsURL(node.id, vm.name, 'serial')} label="Serial console — {vm.name}" />
		{/key}
	</div>
	<p class="hint">Press Enter if the screen stays empty. Linux guests need <code>console=ttyS0</code> (x86) or <code>console=ttyAMA0</code> (ARM) on the kernel command line for boot messages and a login prompt.</p>
{:else}
	<div class="card empty">This VM has no {mode === 'graphical' ? 'VNC display' : 'serial console'}.</div>
{/if}

<style>
	h3 {
		margin: 1.25rem 0 0.5rem;
		font-size: 0.95rem;
	}
	h3:first-child {
		margin-top: 0;
	}
	.clients {
		margin: 0.75rem 0 0;
	}
	.clients dt {
		font-weight: 600;
		margin-top: 0.75rem;
	}
	.clients dt .muted {
		font-weight: 400;
		font-size: 0.85em;
		margin-left: 0.35rem;
	}
	.clients dd {
		margin: 0.35rem 0 0;
	}
	.clients .hint {
		display: block;
		margin-top: 0.25rem;
	}
	.cmd {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		padding: 0.5rem 0.75rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface-2);
		overflow-x: auto;
	}
	.cmd code {
		flex: 1;
		white-space: nowrap;
	}
	.empty :global(svg) {
		opacity: 0.5;
	}
</style>
