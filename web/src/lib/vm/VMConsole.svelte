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
	let copied = $state(false);
	const viewerCmd = $derived(`virt-viewer --connect ${connectURI} ${vm.name}`);
	async function copy() {
		await navigator.clipboard?.writeText(viewerCmd);
		copied = true;
		setTimeout(() => (copied = false), 1500);
	}
</script>

<div class="filters" style="margin-bottom:1rem">
	<div class="seg" role="radiogroup" aria-label="Console type">
		<button role="radio" aria-checked={mode === 'graphical'} class:on={mode === 'graphical'} disabled={!vnc} onclick={() => (mode = 'graphical')}><Icon name="monitor" size={14} /> Graphical (VNC)</button>
		<button role="radio" aria-checked={mode === 'serial'} class:on={mode === 'serial'} disabled={!vm.serial} onclick={() => (mode = 'serial')}><Icon name="terminal" size={14} /> Serial</button>
		<button role="radio" aria-checked={mode === 'spice'} class:on={mode === 'spice'} onclick={() => (mode = 'spice')}><Icon name="external" size={14} /> Desktop viewer</button>
	</div>
</div>

{#if mode === 'spice'}
	<div class="card">
		<div class="card-body">
			<p style="margin-top:0">
				{#if spice}This VM uses <strong>SPICE</strong>, which browsers cannot display. {/if}Open the console in
				<a href="https://virt-manager.org/download" target="_blank" rel="noreferrer">virt-viewer</a> (Linux, Windows, macOS via Homebrew) — it tunnels over SSH by itself:
			</p>
			<div class="cmd">
				<code class="mono">{viewerCmd}</code>
				<button class="btn sm" onclick={copy}><Icon name={copied ? 'check' : 'copy'} size={14} /> {copied ? 'Copied' : 'Copy'}</button>
			</div>
			<p class="hint">Graphics: {vm.graphics.map((g) => `${g.type} on ${g.listen}:${g.port > 0 ? g.port : 'auto'}`).join(', ') || 'none configured'}. Add a VNC display under Settings → XML to use the browser console.</p>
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
