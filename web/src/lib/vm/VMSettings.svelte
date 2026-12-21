<script lang="ts">
	import { untrack } from 'svelte';
	import { vmApi, type MachineChoices, type Settings } from '../api';
	import Icon from '../components/Icon.svelte';
	import CpuPicker from './CpuPicker.svelte';
	import XmlEditor from '../components/XmlEditor.svelte';
	import { change, isRunning, MiB, type VMProps } from './util';
	import { session } from '../stores/session.svelte';
	const operator = $derived(session.can('operator'));
	const admin = $derived(session.can('admin'));

	let { node, vm, reload }: VMProps = $props();
	const cfg = $derived(vm.next ?? vm);

	// ---- general ----
	let title = $state('');
	let description = $state('');
	let vcpus = $state(1);
	let maxVcpus = $state(1);
	let cpuMode = $state('');
	let cpuModel = $state('');
	let memMiB = $state(1024);
	let maxMemMiB = $state(1024);
	let autostart = $state(false);
	let boot = $state<{ dev: string; on: boolean }[]>([]);
	const bootNames: Record<string, string> = { hd: 'Hard disk', cdrom: 'CD/DVD', network: 'Network (PXE)', fd: 'Floppy' };
	// "Boot from this device first" switches the VM to per-device boot
	// order, which replaces the by-type list below.
	const perDevice = $derived(
		cfg.bootOrder.length === 0
			? [
					...cfg.disks.filter((d) => d.bootOrder).map((d) => ({ order: d.bootOrder!, label: `${d.target} (${d.device}, ${d.bus})` })),
					...cfg.interfaces.filter((i) => i.bootOrder).map((i) => ({ order: i.bootOrder!, label: `network ${i.mac}` }))
				].sort((a, b) => a.order - b.order)
			: []
	);
	let byType = $state(false);

	function resetForm() {
		byType = false;
		title = cfg.title ?? '';
		description = cfg.description ?? '';
		vcpus = cfg.vcpus;
		maxVcpus = cfg.maxVcpus;
		cpuMode = cfg.cpuMode || 'host-passthrough';
		cpuModel = cfg.cpuModel ?? '';
		memMiB = Math.round(cfg.memoryBytes / MiB);
		maxMemMiB = Math.round(cfg.maxMemoryBytes / MiB);
		autostart = vm.autostart;
		const order = cfg.bootOrder.length ? cfg.bootOrder : ['hd'];
		boot = [...order.map((d) => ({ dev: d, on: true })), ...['hd', 'cdrom', 'network'].filter((d) => !order.includes(d)).map((d) => ({ dev: d, on: false }))];
	}
	// Reset only when another VM is shown, not on every background reload
	// (that would discard edits in progress).
	const uuid = $derived(vm.uuid);
	$effect.pre(() => {
		void uuid;
		untrack(resetForm);
	});

	const dirty = $derived.by(() => {
		const s: Settings = {};
		if (title !== (cfg.title ?? '')) s.title = title;
		if (description !== (cfg.description ?? '')) s.description = description;
		if (vcpus !== cfg.vcpus) s.vcpus = vcpus;
		if (maxVcpus !== cfg.maxVcpus) s.maxVcpus = maxVcpus;
		if (cpuMode !== (cfg.cpuMode || 'host-passthrough') || (cpuMode === 'custom' && cpuModel !== (cfg.cpuModel ?? ''))) {
			s.cpuMode = cpuMode;
			if (cpuMode === 'custom') s.cpuModel = cpuModel;
		}
		if (memMiB * MiB !== Math.round(cfg.memoryBytes / MiB) * MiB) s.memoryBytes = memMiB * MiB;
		if (maxMemMiB * MiB !== Math.round(cfg.maxMemoryBytes / MiB) * MiB) s.maxMemoryBytes = maxMemMiB * MiB;
		if (autostart !== vm.autostart) s.autostart = autostart;
		const order = boot.filter((b) => b.on).map((b) => b.dev);
		if (byType || order.join() !== (cfg.bootOrder.length ? cfg.bootOrder : ['hd']).join()) s.bootOrder = order;
		return s;
	});
	const hasChanges = $derived(Object.keys(dirty).length > 0);
	const invalid = $derived((cpuMode === 'custom' && !cpuModel) || vcpus < 1 || vcpus > maxVcpus || memMiB < 64 || memMiB > maxMemMiB || !boot.some((b) => b.on));
	let saving = $state(false);
	async function save() {
		saving = true;
		await change(() => vmApi.settings(node.id, vm.name, dirty), 'Settings saved', reload);
		saving = false;
	}
	function move(i: number, d: number) {
		const j = i + d;
		if (j < 0 || j >= boot.length) return;
		[boot[i], boot[j]] = [boot[j], boot[i]];
	}

	// ---- machine type ----
	let machineOpen = $state(false);
	let machines = $state<MachineChoices | null>(null);
	let machineErr = $state('');
	let machine = $state('');
	let machineSaving = $state(false);
	async function openMachine() {
		machineOpen = true;
		machines = null;
		machineErr = '';
		try {
			machines = await vmApi.machines(node.id, vm.name);
			machine = machines.current;
		} catch (e) {
			machineErr = (e as Error).message;
		}
	}
	const pick = $derived(machines?.choices.find((c) => c.name === machine));
	function machineLabel(c: MachineChoices['choices'][number]) {
		const where = c.all ? 'all nodes' : c.nodes.length ? `only ${c.nodes.join(', ')}` : 'this node only';
		return `${c.name} · ${where}${c.name === machines?.recommended ? ' (recommended)' : ''}${c.name === machines?.current ? ' (current)' : ''}`;
	}
	async function saveMachine() {
		machineSaving = true;
		const ok = await change(() => vmApi.settings(node.id, vm.name, { machine }), `Machine type set to ${machine}`, reload);
		machineSaving = false;
		if (ok) machineOpen = false;
	}

	// ---- XML ----
	let xml = $state('');
	let xmlOrig = $state('');
	let xmlOpen = $state(false);
	let xmlErr = $state('');
	async function loadXML() {
		xmlErr = '';
		try {
			xml = xmlOrig = await vmApi.xml(node.id, vm.name, true);
		} catch (e) {
			xmlErr = (e as Error).message;
		}
	}
	// Load when the editor opens or another VM is shown. Untracked: loadXML
	// reads node and vm, which the page replaces on every background reload
	// (every 5 s), and reloading then would wipe the text being edited.
	$effect(() => {
		void uuid;
		if (xmlOpen) untrack(loadXML);
	});
	async function saveXML() {
		const ok = await change(() => vmApi.defineXML(node.id, vm.name, xml), 'XML saved', reload);
		if (ok) await loadXML();
	}
</script>

<div class="grid">
	<div class="card lg-7">
		<div class="card-header"><h2 class="card-title">General</h2></div>
		<form class="card-body" onsubmit={(e) => { e.preventDefault(); save(); }}>
			{#if isRunning(vm.state)}
				<div class="alert info" style="margin-bottom:1rem"><Icon name="info" /> <div>The VM is running. CPU, memory and boot changes are saved to its configuration and apply after the next shutdown and start. Title, description and autostart apply right away.</div></div>
			{/if}
			<div class="form-grid">
				<label class="field"><span>Title</span><input class="input" bind:value={title} placeholder="shown instead of the name" /></label>
				<label class="field"><span>Name</span><input class="input mono" value={vm.name} disabled /></label>
			</div>
			<label class="field"><span>Description</span><textarea class="input" style="min-height:3.5rem;font-family:inherit" bind:value={description}></textarea></label>

			<div class="section-title">CPU</div>
			<div class="form-grid">
				<label class="field"><span>vCPUs</span><input class="input" type="number" min="1" max={maxVcpus} bind:value={vcpus} /></label>
				<label class="field"><span>Maximum vCPUs <small>(hot-plug limit)</small></span><input class="input" type="number" min="1" bind:value={maxVcpus} /></label>
				<CpuPicker nodeId={node.id} machine={cfg.machine} kvm={vm.type !== 'qemu'} bind:mode={cpuMode} bind:model={cpuModel} />
			</div>

			<div class="section-title">Memory</div>
			<div class="form-grid">
				<label class="field"><span>Memory (MiB)</span><input class="input" type="number" min="64" step="1" max={maxMemMiB} bind:value={memMiB} /><small>{(memMiB / 1024).toFixed(1)} GiB</small></label>
				<label class="field"><span>Maximum memory (MiB)</span><input class="input" type="number" min="64" step="1" bind:value={maxMemMiB} /><small>balloon limit</small></label>
			</div>

			<div class="section-title">Boot order</div>
			{#if perDevice.length && !byType}
				<div class="alert info" style="margin-bottom:0.75rem">
					<Icon name="info" />
					<div>
						Boots per device: {perDevice.map((p) => p.label).join(' → ')}.
						<button type="button" class="btn sm" style="margin-top:0.5rem;display:flex" onclick={() => (byType = true)}>Use the order by device type instead</button>
					</div>
				</div>
			{/if}
			<ol class="boot" class:dim={perDevice.length > 0 && !byType}>
				{#each boot as b, i (b.dev)}
					<li>
						<label class="check" style="margin:0"><input type="checkbox" bind:checked={b.on} /> <span>{bootNames[b.dev] ?? b.dev}</span></label>
						<span class="spacer"></span>
						<button type="button" class="btn sm icon ghost" aria-label="Move {bootNames[b.dev]} up" disabled={i === 0} onclick={() => move(i, -1)}><Icon name="chevron-down" size={14} class="up" /></button>
						<button type="button" class="btn sm icon ghost" aria-label="Move {bootNames[b.dev]} down" disabled={i === boot.length - 1} onclick={() => move(i, 1)}><Icon name="chevron-down" size={14} /></button>
					</li>
				{/each}
			</ol>

			<label class="check"><input type="checkbox" bind:checked={autostart} /> <span>Start automatically when the host boots</span></label>

			{#if operator}<div class="toolbar" style="justify-content:flex-end;margin-top:1rem">
				<button type="button" class="btn" disabled={!hasChanges || saving} onclick={resetForm}>Reset</button>
				<button class="btn primary" disabled={!hasChanges || invalid || saving}><Icon name="save" size={16} /> Save</button>
			</div>{/if}
		</form>
	</div>

	<div class="card lg-5">
		<div class="card-header"><h2 class="card-title">Hardware</h2></div>
		<dl class="info">
			<dt>Machine</dt>
			<dd>
				<span class="mono">{cfg.arch} · {cfg.machine}</span>
				{#if operator && !machineOpen}<button class="btn ghost sm" onclick={openMachine}>Change</button>{/if}
			</dd>
			<dt>Firmware</dt><dd>{vm.firmware === 'efi' ? 'UEFI' : 'BIOS'}{vm.secureBoot ? ' · Secure Boot' : ''}</dd>
			<dt>TPM</dt><dd>{vm.tpm ?? 'none'}</dd>
			<dt>Video</dt><dd>{vm.video ?? 'none'}</dd>
			<dt>Graphics</dt><dd>{vm.graphics.map((g) => g.type).join(', ') || 'none'}</dd>
			<dt>Guest agent channel</dt><dd>{vm.guestAgent ? 'yes' : 'no'}</dd>
		</dl>
		{#if machineOpen}
			<div class="machine">
				{#if machineErr}
					<div class="alert">{machineErr}</div>
				{:else if !machines}
					<div class="muted"><Icon name="loader" size={14} class="spin" /> Reading the machine types of every node…</div>
				{:else if machines.choices.length === 0}
					<p class="hint">This VM's machine type has no version to choose from. Change it in the XML below.</p>
				{:else}
					<label class="field">
						<span>Machine type</span>
						<select class="input mono" bind:value={machine}>
							{#each machines.choices as c (c.name)}<option value={c.name}>{machineLabel(c)}</option>{/each}
						</select>
					</label>
					{#if pick && !pick.all}
						<p class="hint warn-text">Only {pick.nodes.join(', ')} can run this machine type, so the VM can't move to the other nodes.{machines.recommended ? ` ${machines.recommended} works on all of them.` : ''}</p>
					{:else}
						<p class="hint">Newer machine types add features of newer QEMU versions; most guests don't notice the difference. A VM can only run on nodes that offer its machine type.</p>
					{/if}
					{#if machines.unknown?.length}<p class="hint">Couldn't read the machine types of {machines.unknown.join(', ')}.</p>{/if}
					{#if isRunning(vm.state) && machine !== machines.current}<p class="hint">The VM is running: the change applies after the next shutdown and start.</p>{/if}
				{/if}
				<div class="toolbar" style="justify-content:flex-end;margin-top:.5rem">
					<button class="btn" onclick={() => (machineOpen = false)}>Cancel</button>
					{#if machines?.choices.length}
						<button class="btn primary" disabled={machineSaving || machine === machines.current} onclick={saveMachine}><Icon name="save" size={16} /> Save</button>
					{/if}
				</div>
			</div>
		{/if}
		<p class="hint" style="padding:0 1rem 1rem">Firmware and other devices can be changed in the XML below.</p>
	</div>

	{#if operator}
	<div class="card">
		<div class="card-header">
			<h2 class="card-title">XML definition</h2>
			<span class="spacer"></span>
			<button class="btn sm" onclick={() => (xmlOpen = !xmlOpen)}><Icon name="code" size={14} /> {xmlOpen ? 'Hide' : admin ? 'Edit XML' : 'View XML'}</button>
		</div>
		{#if xmlOpen}
			<div class="card-body">
				{#if xmlErr}<div class="alert" style="margin-bottom:.75rem">{xmlErr}</div>{/if}
				<p class="hint" style="margin-top:0">The persistent definition. libvirt validates it when saving; the name and UUID must stay the same. See the <a href="https://libvirt.org/formatdomain.html" target="_blank" rel="noreferrer">domain XML reference</a>.</p>
				<XmlEditor bind:value={xml} readonly={!admin} label="Domain XML" />
				{#if admin}<div class="toolbar" style="justify-content:flex-end;margin-top:.75rem">
					<button class="btn" disabled={xml === xmlOrig} onclick={() => (xml = xmlOrig)}>Discard</button>
					<button class="btn primary" disabled={xml === xmlOrig} onclick={saveXML}><Icon name="save" size={16} /> Save XML</button>
				</div>{/if}
			</div>
		{/if}
	</div>
	{/if}
</div>

<style>
	.machine {
		padding: 0 1rem 0.5rem;
	}
	.warn-text {
		color: var(--warning);
	}
	.boot.dim {
		opacity: 0.55;
	}
	.boot {
		list-style: none;
		padding: 0;
		margin: 0 0 1rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
	}
	.boot li {
		display: flex;
		align-items: center;
		gap: 0.25rem;
		padding: 0.3rem 0.5rem;
	}
	.boot li + li {
		border-top: 1px solid var(--border);
	}
	.boot :global(.up) {
		transform: rotate(180deg);
	}
</style>
