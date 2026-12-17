<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { hostApi, type CloudInitSpec, type CreateOptions, type CreateRequest, type DiskSpec, type NICSpec, type FilesystemSpec } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import VolumePicker from '#lib/components/VolumePicker.svelte';
	import CloudInitStep from '#lib/vm/CloudInitStep.svelte';
	import { imageSites, remember } from '#lib/vm/cloudinit.ts';
	import CpuPicker from '#lib/vm/CpuPicker.svelte';
	import { bytes } from '#lib/format.ts';
	import { live } from '#lib/stores/live.svelte.ts';
	import { session } from '#lib/stores/session.svelte.ts';
	import { toasts } from '#lib/stores/toast.svelte.ts';
	import { presets, type OSPreset } from '#lib/vm/presets.ts';
	import { GiB } from '#lib/vm/util.ts';

	const id = $derived(page.params.id ?? '');
	const node = $derived(live.byId(id));

	let opts = $state<CreateOptions | null>(null);
	let loadErr = $state('');
	$effect(() => {
		hostApi
			.createOptions(id)
			.then((o) => {
				opts = o;
				applyDefaults(o);
			})
			.catch((e) => (loadErr = e.message));
	});

	// ---- form state ----
	let presetId = $state('debian');
	const preset = $derived(presets.find((p) => p.id === presetId) ?? presets[0]);
	let name = $state('');
	let title = $state('');
	let description = $state('');
	// Where the system comes from. "cloud" copies a cloud image into the new
	// boot disk; the server sees it as install "import".
	let source = $state<CreateRequest['install'] | 'cloud'>('iso');
	const install = $derived<CreateRequest['install']>(source === 'cloud' ? 'import' : source);
	let iso = $state('');
	let cloudImage = $state('');
	let useCloudInit = $state(true);
	let ciSpec = $state<CloudInitSpec>({ mode: 'simple' });
	let ciErr = $state('');
	const cloudInitOn = $derived(useCloudInit && (source === 'cloud' || source === 'import'));
	let vcpus = $state(2);
	let memGiB = $state(2);
	let cpuMode = $state('host-passthrough');
	let cpuModel = $state('');
	let machine = $state('');
	let firmware = $state('bios');
	let secureBoot = $state(false);
	let tpm = $state(false);
	type UIDisk = DiskSpec & { sizeGiB: number };
	let disks = $state<UIDisk[]>([]);
	let nics = $state<NICSpec[]>([]);
	let filesystems = $state<FilesystemSpec[]>([]);
	let graphics = $state<CreateRequest['graphics']>('vnc');
	let video = $state('');
	let serial = $state(true);
	let guestAgent = $state(true);
	let rng = $state(true);
	let autostart = $state(false);
	let start = $state(true);

	function defaultPool(o: CreateOptions) {
		return o.pools.find((p) => p.active && p.name === 'default')?.name ?? o.pools.find((p) => p.active)?.name ?? '';
	}
	function applyDefaults(o: CreateOptions) {
		machine = o.caps.defaultMachine;
		const net = o.networks.find((n) => n.active && n.name === 'default') ?? o.networks.find((n) => n.active);
		nics = net ? [{ type: 'network', source: net.name, model: '' }] : o.bridges.length && session.can('admin') ? [{ type: 'bridge', source: o.bridges[0], model: '' }] : [];
		applyPreset(preset);
	}
	function applyPreset(p: OSPreset) {
		vcpus = Math.min(p.vcpus, node?.info?.cpus ?? p.vcpus);
		memGiB = p.memGiB;
		const caps = opts?.caps;
		const efiOK = caps?.firmwares.includes('efi') ?? true;
		firmware = caps && !caps.firmwares.includes('bios') ? 'efi' : p.efi && efiOK ? 'efi' : 'bios';
		secureBoot = !!p.secureBoot && firmware === 'efi' && !!caps?.secureBoot;
		tpm = !!p.tpm && !!caps?.tpm;
		cpuMode = caps?.domainType === 'kvm' ? 'host-passthrough' : 'maximum';
		const pool = opts ? defaultPool(opts) : '';
		const keep = disks.filter((d) => d.mode !== 'new' && d.mode !== 'copy');
		disks = [{ mode: source === 'cloud' ? 'copy' : 'new', source: source === 'cloud' ? cloudImage : undefined, pool, sizeGiB: p.diskGiB, format: 'qcow2', bus: '' }, ...keep];
		guestAgent = p.family !== 'other';
	}
	function pickPreset(id: string) {
		presetId = id;
		applyPreset(presets.find((p) => p.id === id)!);
	}

	// ---- steps ----
	const steps = $derived([
		{ id: 'os', label: 'Operating system' },
		{ id: 'install', label: 'Installation' },
		...(cloudInitOn ? [{ id: 'cloudinit', label: presetId === 'talos' ? 'Machine config' : 'First boot (cloud-init)' }] : []),
		{ id: 'hw', label: 'CPU & memory' },
		{ id: 'storage', label: 'Storage' },
		{ id: 'network', label: 'Network' },
		{ id: 'devices', label: 'Display & devices' },
		{ id: 'review', label: 'Review' }
	]);
	// The current step, by id: switching cloud-init on or off adds or
	// removes a step, and that mustn't move you to another one.
	let stepId = $state('os');
	const step = $derived(Math.max(0, steps.findIndex((s) => s.id === stepId)));
	const go = (i: number) => (stepId = steps[i]?.id ?? stepId);

	const nameErr = $derived(
		!name
			? 'Required'
			: !/^[A-Za-z0-9][A-Za-z0-9_.+-]{0,63}$/.test(name)
				? 'Use letters, digits and _ . + - (start with a letter or digit)'
				: opts?.existing?.includes(name)
					? 'A VM with this name already exists on this node'
					: ''
	);
	const stepErr = $derived.by((): string => {
		switch (steps[step].id) {
			case 'os':
				return nameErr;
			case 'install':
				if (source === 'cloud' && !cloudImage) return 'Choose the cloud image';
				if (install === 'iso' && !iso) return 'Choose the installation ISO';
				if (source === 'import' && !disks.some((d) => d.mode === 'existing' && d.path)) return 'Choose the disk image to import';
				if (install === 'pxe' && nics.length === 0) return 'Network boot needs a network interface';
				return '';
			case 'hw':
				if (vcpus < 1) return 'At least 1 vCPU';
				if (memGiB < 0.0625) return 'At least 64 MiB';
				if (tpm && !opts?.caps.tpm) return 'This host cannot emulate a TPM';
				return '';
			case 'cloudinit':
				return ciErr;
			case 'storage':
				for (const d of disks) {
					if ((d.mode === 'new' || d.mode === 'copy') && (!d.pool || d.sizeGiB <= 0)) return 'Every new disk needs a pool and a size';
					if (d.mode === 'existing' && !d.path) return 'Choose an image for every existing disk';
				}
				return '';
			case 'network':
				return nics.some((n) => !n.source) ? 'Choose where each interface connects' : '';
		}
		return '';
	});

	// When importing, make sure there is an "existing" disk first.
	$effect(() => {
		if (source === 'import' && !disks.some((d) => d.mode === 'existing')) {
			disks = [{ mode: 'existing', path: '', sizeGiB: 0, bus: '' }, ...disks.filter((d) => d.mode !== 'new' && d.mode !== 'copy')];
		}
	});
	// A cloud image becomes a copy in the first disk; other sources turn
	// that copy back into an empty new disk.
	$effect(() => {
		const first = disks[0];
		if (source === 'cloud') {
			if (first?.mode === 'copy') {
				if (first.source !== cloudImage) first.source = cloudImage;
			} else if (first?.mode === 'new') {
				first.mode = 'copy';
				first.source = cloudImage;
			} else if (opts) {
				disks = [{ mode: 'copy', source: cloudImage, pool: defaultPool(opts), sizeGiB: preset.diskGiB, format: 'qcow2', bus: '' }, ...disks.filter((d) => d.mode !== 'existing')];
			}
		} else if (disks.some((d) => d.mode === 'copy')) {
			disks = disks.map((d) => (d.mode === 'copy' ? { ...d, mode: 'new', source: undefined } : d));
		}
	});


	const request = $derived<CreateRequest>({
		name,
		title: title || undefined,
		description: description || undefined,
		osinfo: preset.osinfo,
		osName: (preset.name ?? preset.label) || undefined,
		osFamily: preset.family,
		machine,
		firmware,
		secureBoot,
		tpm,
		vcpus,
		cpuMode,
		cpuModel: cpuMode === 'custom' ? cpuModel : undefined,
		memoryBytes: Math.round(memGiB * GiB),
		install,
		iso: install === 'iso' ? iso : undefined,
		// Existing images keep their own format (the server asks libvirt).
		disks: disks.map(({ sizeGiB, ...d }) => ({ ...d, format: d.mode === 'new' || d.mode === 'copy' ? d.format : undefined, sizeBytes: Math.round(sizeGiB * GiB) })),
		cloudInit: cloudInitOn ? ciSpec : undefined,
		nics,
		filesystems,
		graphics,
		video: video || undefined,
		guestAgent,
		rng,
		serial,
		autostart,
		start
	});

	let xml = $state('');
	let xmlErr = $state('');
	$effect(() => {
		if (steps[step].id !== 'review') return;
		const r = $state.snapshot(request);
		hostApi
			.create(id, r as CreateRequest, true)
			.then((p) => {
				xml = p.xml ?? '';
				xmlErr = '';
			})
			.catch((e) => {
				xml = '';
				xmlErr = e.message;
			});
	});

	let creating = $state(false);
	async function create() {
		creating = true;
		try {
			const r = await hostApi.create(id, $state.snapshot(request) as CreateRequest);
			if (cloudInitOn && ciSpec.mode === 'simple' && ciSpec.simple) remember(ciSpec.simple);
			toasts.push('success', `Created ${name}`);
			for (const w of r.warnings ?? []) toasts.push('error', w, 12000);
			goto(`/nodes/${encodeURIComponent(id)}/vms/${encodeURIComponent(name)}${start && graphics !== 'none' ? '?tab=console' : ''}`);
		} catch (e) {
			toasts.push('error', (e as Error).message, 12000);
		}
		creating = false;
	}

	const groups = $derived([...new Set(presets.map((p) => p.group))]);
	const totalDisk = $derived(disks.filter((d) => d.mode === 'new' || d.mode === 'copy').reduce((a, d) => a + d.sizeGiB, 0));
	const baseName = (p: string) => p.split('/').pop() ?? p;
	const ciSummary = $derived.by(() => {
		if (!cloudInitOn) return '';
		if (ciSpec.mode === 'custom') return presetId === 'talos' ? 'Talos machine config' : `your cloud-config (${(ciSpec.userData ?? '').split('\n').length} lines)${ciSpec.networkConfig?.trim() ? ' + network-config' : ''}`;
		const s = ciSpec.simple;
		if (!s) return '';
		const keys = s.sshKeys?.length ?? 0;
		return [`user ${s.user}`, keys ? `${keys} SSH key${keys > 1 ? 's' : ''}` : '', s.password ? 'password' : '', s.packages?.length ? `${s.packages.length} package${s.packages.length > 1 ? 's' : ''}` : '', s.network ? `fixed ${s.network.address}` : 'DHCP']
			.filter(Boolean)
			.join(' · ');
	});
	const hostMem = $derived(node?.info?.memoryBytes ?? 0);
	const ifaceLabel = (n: NICSpec) => (n.type === 'network' ? `network ${n.source}` : n.type === 'bridge' ? `bridge ${n.source}` : `macvtap on ${n.source}`);
</script>

<svelte:head><title>Create VM · {node?.name ?? id} · virtdock</title></svelte:head>

<div class="page-header">
	<div class="title">
		<div class="pretitle"><a href="/nodes">Nodes</a> / <a href="/nodes/{encodeURIComponent(id)}?tab=vms">{node?.name ?? id}</a></div>
		<h1>Create virtual machine</h1>
	</div>
</div>

{#if loadErr}
	<div class="alert">{loadErr}</div>
{:else if !opts}
	<div class="empty">Reading host capabilities…</div>
{:else}
	<div class="wizard">
		<nav class="steps" aria-label="Steps">
			<ol>
				{#each steps as s, i (s.id)}
					<li class:done={i < step} class:cur={i === step}>
						<button onclick={() => go(i)} disabled={i > step && !!stepErr} aria-current={i === step ? 'step' : undefined}>
							<span class="num">{#if i < step}<Icon name="check" size={12} />{:else}{i + 1}{/if}</span>
							<span class="lbl">{s.label}</span>
						</button>
					</li>
				{/each}
			</ol>
		</nav>

		<div class="card main">
			<div class="card-header"><h2 class="card-title">{steps[step].label}</h2><span class="spacer"></span><span class="muted small">Step {step + 1} of {steps.length}</span></div>
			<div class="card-body">
				{#if steps[step].id === 'os'}
					<div class="form-grid">
						<label class="field">
							<span>Name</span>
							<input class="input mono" bind:value={name} placeholder="web-01" autocomplete="off" aria-invalid={!!name && !!nameErr} />
							{#if name && nameErr}<small class="err">{nameErr}</small>{:else}<small>Used by libvirt and in file names</small>{/if}
						</label>
						<label class="field"><span>Title <small>(optional)</small></span><input class="input" bind:value={title} placeholder="Web server" /></label>
					</div>
					<label class="field"><span>Description <small>(optional)</small></span><textarea class="input" style="min-height:3rem;font-family:inherit" bind:value={description}></textarea></label>
					<div class="section-title">Operating system</div>
					{#each groups as g (g)}
						<div class="os-group">
							<div class="muted small">{g}</div>
							<div class="os-grid" role="radiogroup" aria-label="{g} operating systems">
								{#each presets.filter((p) => p.group === g) as p (p.id)}
									<button role="radio" aria-checked={presetId === p.id} class="os" class:on={presetId === p.id} onclick={() => pickPreset(p.id)}>
										<strong>{p.label}</strong>
										<span class="muted small">{p.vcpus} vCPU · {p.memGiB < 1 ? p.memGiB * 1024 + ' MiB' : p.memGiB + ' GiB'} · {p.diskGiB} GiB</span>
									</button>
								{/each}
							</div>
						</div>
					{/each}
					{#if preset.note}<div class="alert info"><Icon name="info" /> <div>{preset.note}</div></div>{/if}
				{:else if steps[step].id === 'install'}
					<div class="choices" role="radiogroup" aria-label="Installation source">
						{#each [
							{ v: 'iso', t: 'Install from ISO image', d: 'Boot an installer from a CD/DVD image stored on the host' },
							{ v: 'cloud', t: 'Cloud image', d: 'Copy a ready-made image (Debian, Ubuntu, Fedora…) and set it up on the first boot. Ready in a minute.' },
							{ v: 'import', t: 'Use an existing disk', d: 'Boot a prepared disk image (qcow2/raw) as it is, without copying it' },
							{ v: 'pxe', t: 'Network boot (PXE)', d: 'Boot from a PXE/iPXE server on the network' },
							{ v: 'none', t: 'Empty VM', d: 'Create the VM only; attach media later' }
						] as c (c.v)}
							<label class="choice" class:on={source === c.v}>
								<input type="radio" name="install" value={c.v} bind:group={source} />
								<span><strong>{c.t}</strong><small class="muted">{c.d}</small></span>
							</label>
						{/each}
					</div>
					{#if source === 'cloud'}
						<div class="section-title">Cloud image</div>
						<VolumePicker nodeId={id} bind:path={cloudImage} label="Cloud image" filter={(v) => !/\.iso$/i.test(v.name)} />
						<p class="hint">
							virtdock copies it into the VM's new disk and grows that to the size you choose under Storage, so the image stays as it is for the next VM.
							{#if imageSites[presetId]}No image yet? Use <em>Download from URL…</em> in the picker above, from <a href={imageSites[presetId].url} target="_blank" rel="noreferrer">{imageSites[presetId].label}</a>.{:else}No image yet? Use <em>Download from URL…</em> in the picker above.{/if}
						</p>
						<label class="check"><input type="checkbox" bind:checked={useCloudInit} /> <span>Set it up on the first boot with {presetId === 'talos' ? 'a Talos machine config' : 'cloud-init'} <small class="muted">— account, SSH key, packages; the next step</small></span></label>
					{:else if install === 'iso'}
						<div class="section-title">Installation media</div>
						<VolumePicker nodeId={id} bind:path={iso} label="ISO image" filter={(v) => /\.iso$/i.test(v.name)} />
					{:else if source === 'import'}
						<div class="section-title">Disk image to boot from</div>
						{#each disks.filter((d) => d.mode === 'existing').slice(0, 1) as d, i (i)}
							<VolumePicker nodeId={id} bind:path={d.path} label="Disk image" filter={(v) => !/\.iso$/i.test(v.name)} />
						{/each}
						<p class="hint">The image is used in place (not copied). For a cloud image you want to keep as it is, choose <em>Cloud image</em> instead.</p>
						<label class="check"><input type="checkbox" bind:checked={useCloudInit} /> <span>Set it up on the first boot with cloud-init <small class="muted">— only if the image runs cloud-init and hasn't been set up yet</small></span></label>
					{/if}
				{:else if steps[step].id === 'cloudinit'}
					<!-- CloudInitStep is below, outside this chain, so it keeps what was typed on other steps. -->
				{:else if steps[step].id === 'hw'}
					<div class="form-grid">
						<label class="field">
							<span>vCPUs</span>
							<input class="input" type="number" min="1" max={opts.caps.maxVcpus} bind:value={vcpus} />
							<small>host has {node?.info?.cpus ?? '?'} CPUs</small>
						</label>
						<label class="field">
							<span>Memory (GiB)</span>
							<input class="input" type="number" min="0.25" step="0.25" bind:value={memGiB} />
							<small>{bytes(hostMem)} on the host{hostMem && memGiB * GiB > hostMem * 0.8 ? ' — that is most of it!' : ''}</small>
						</label>
						<CpuPicker nodeId={id} {machine} kvm={opts.caps.domainType === 'kvm'} bind:mode={cpuMode} bind:model={cpuModel} />
					</div>
					{#if opts.caps.domainType !== 'kvm'}
						<div class="alert info"><Icon name="alert" /> <div>KVM is not available on this host, so the VM runs in <strong>software emulation</strong> ({opts.caps.arch}). Expect it to be very slow.</div></div>
					{/if}
					<div class="section-title">Firmware</div>
					<div class="form-grid">
						<label class="field">
							<span>Firmware</span>
							<select class="input" bind:value={firmware}>
								{#if opts.caps.firmwares.includes('bios')}<option value="bios">BIOS (legacy)</option>{/if}
								{#if opts.caps.firmwares.includes('efi')}<option value="efi">UEFI</option>{/if}
							</select>
						</label>
						<label class="field">
							<span>Machine type</span>
							<select class="input" bind:value={machine}>
								{#each opts.caps.machines as m (m)}<option value={m}>{m}{m === opts.caps.defaultMachine ? ' (recommended)' : ''}</option>{/each}
							</select>
						</label>
					</div>
					<label class="check">
						<input type="checkbox" bind:checked={secureBoot} disabled={firmware !== 'efi' || !opts.caps.secureBoot} />
						<span>Secure Boot {#if !opts.caps.secureBoot}<small class="muted">— no Secure Boot firmware on this host</small>{/if}</span>
					</label>
					<label class="check">
						<input type="checkbox" bind:checked={tpm} disabled={!opts.caps.tpm} />
						<span>Emulated TPM 2.0 {#if !opts.caps.tpm}<small class="muted">— install <code>swtpm</code> on the host to enable</small>{/if}</span>
					</label>
				{:else if steps[step].id === 'storage'}
					{#each disks as d, i (i)}
						<div class="item">
							<div class="item-head">
								<strong>Disk {i + 1}</strong>
								{#if d.mode === 'copy'}<span class="badge info">copy of {baseName(d.source ?? '') || 'the cloud image'}</span>{/if}
								<span class="spacer"></span>
								{#if d.mode !== 'copy'}<div class="seg" role="radiogroup" aria-label="Disk {i + 1} type">
									<button role="radio" aria-checked={d.mode === 'new'} class:on={d.mode === 'new'} onclick={() => { d.mode = 'new'; d.pool ||= defaultPool(opts!); d.sizeGiB ||= 20; }}>New</button>
									<button role="radio" aria-checked={d.mode === 'existing'} class:on={d.mode === 'existing'} onclick={() => { d.mode = 'existing'; d.path ??= ''; }}>Existing</button>
									<button role="radio" aria-checked={d.mode === 'cdrom'} class:on={d.mode === 'cdrom'} onclick={() => { d.mode = 'cdrom'; d.path ??= ''; }}>CD/DVD</button>
								</div>{/if}
								<button class="btn sm ghost icon" aria-label="Remove disk {i + 1}" onclick={() => disks.splice(i, 1)}><Icon name="trash" size={14} /></button>
							</div>
							{#if d.mode === 'new' || d.mode === 'copy'}
								<div class="form-grid">
									<label class="field">
										<span>Pool</span>
										<select class="input" bind:value={d.pool}>
											{#each opts.pools.filter((p) => p.active) as p (p.name)}<option value={p.name}>{p.name} — {bytes(p.available)} free</option>{/each}
										</select>
									</label>
									<label class="field"><span>Size (GiB)</span><input class="input" type="number" min="1" bind:value={d.sizeGiB} />{#if d.mode === 'copy'}<small>Grown to this; never smaller than the image</small>{/if}</label>
									<label class="field">
										<span>Format</span>
										<select class="input" bind:value={d.format}><option value="qcow2">qcow2 (thin, snapshots)</option><option value="raw">raw</option></select>
									</label>
									<label class="field">
										<span>Bus</span>
										<select class="input" bind:value={d.bus}>
											<option value="">auto ({preset.family === 'windows' ? 'SATA' : 'virtio'})</option>
											<option value="virtio">virtio</option><option value="scsi">SCSI</option><option value="sata">SATA</option>
										</select>
									</label>
								</div>
							{:else}
								<VolumePicker nodeId={id} bind:path={d.path} label={d.mode === 'cdrom' ? 'ISO image' : 'Disk image'} filter={d.mode === 'cdrom' ? (v) => /\.iso$/i.test(v.name) : undefined} />
							{/if}
						</div>
					{/each}
					<button class="btn sm" onclick={() => disks.push({ mode: 'new', pool: defaultPool(opts!), sizeGiB: 20, format: 'qcow2', bus: '' })}><Icon name="plus" size={14} /> Add disk</button>
					{#if preset.family === 'windows'}<p class="hint">Tip: add a CD/DVD with <code>virtio-win.iso</code> to load storage and network drivers during installation.</p>{/if}
					{#if disks.length === 0}<p class="hint">No disks: the VM can only boot from the network or install media.</p>{/if}
				{:else if steps[step].id === 'network'}
					{#each nics as n, i (i)}
						<div class="item">
							<div class="item-head">
								<strong>Interface {i + 1}</strong>
								<span class="spacer"></span>
								<button class="btn sm ghost icon" aria-label="Remove interface {i + 1}" onclick={() => nics.splice(i, 1)}><Icon name="trash" size={14} /></button>
							</div>
							<div class="form-grid">
								<label class="field">
									<span>Type</span>
									<select class="input" bind:value={n.type} onchange={() => (n.source = n.type === 'network' ? (opts!.networks[0]?.name ?? '') : n.type === 'bridge' ? (opts!.bridges[0] ?? '') : (opts!.interfaces[0] ?? ''))}>
										<option value="network">Virtual network</option>
										{#if session.can('admin')}
											<option value="bridge">Host bridge</option>
											<option value="direct">Direct (macvtap)</option>
										{/if}
									</select>
								</label>
								<label class="field">
									<span>Connect to</span>
									<select class="input" bind:value={n.source}>
										{#if n.type === 'network'}
											{#each opts.networks as net (net.name)}<option value={net.name}>{net.name} — {net.mode}{net.ipv4 ? ' ' + net.ipv4 : ''}{net.active ? '' : ' (inactive)'}</option>{/each}
										{:else if n.type === 'bridge'}
											{#each opts.bridges as b (b)}<option value={b}>{b}</option>{/each}
										{:else}
											{#each opts.interfaces as d (d)}<option value={d}>{d}</option>{/each}
										{/if}
									</select>
								</label>
								<label class="field">
									<span>Model</span>
									<select class="input" bind:value={n.model}>
										<option value="">auto ({preset.family === 'windows' ? 'e1000e' : 'virtio'})</option>
										<option value="virtio">virtio</option><option value="e1000e">e1000e</option><option value="rtl8139">rtl8139</option>
									</select>
								</label>
								<label class="field"><span>MAC <small>(optional)</small></span><input class="input mono" bind:value={n.mac} placeholder="generated" /></label>
							</div>
						</div>
					{/each}
					<button class="btn sm" onclick={() => nics.push({ type: 'network', source: opts!.networks[0]?.name ?? '', model: '' })}><Icon name="plus" size={14} /> Add interface</button>
					{#if nics.length === 0}<p class="hint">Without an interface the VM has no network.</p>{/if}
				{:else if steps[step].id === 'devices'}
					<div class="form-grid">
						<label class="field">
							<span>Graphical console</span>
							<select class="input" bind:value={graphics}>
								<option value="vnc">VNC (opens in the browser)</option>
								{#if !opts.caps.graphics || opts.caps.graphics.includes('spice')}<option value="spice">SPICE (virt-viewer)</option>{/if}
								<option value="none">None (headless, serial only)</option>
							</select>
						</label>
						{#if graphics !== 'none'}
							<label class="field">
								<span>Video</span>
								<select class="input" bind:value={video}>
									<option value="">auto ({preset.family === 'windows' ? 'VGA' : 'virtio'})</option>
									{#each opts.caps.videos?.filter((v) => v !== 'none') ?? ['virtio', 'vga', 'qxl', 'bochs'] as v (v)}<option value={v}>{v}</option>{/each}
								</select>
							</label>
						{/if}
					</div>
					<label class="check"><input type="checkbox" bind:checked={serial} disabled={graphics === 'none'} /> <span>Serial console <small class="muted">— text console in the browser</small></span></label>
					<label class="check"><input type="checkbox" bind:checked={guestAgent} /> <span>QEMU guest agent channel <small class="muted">— IP addresses, clean shutdown, filesystem freeze</small></span></label>
					<label class="check"><input type="checkbox" bind:checked={rng} /> <span>Random number generator <small class="muted">— faster boot entropy</small></span></label>

					{#if session.can('admin')}
					<div class="section-title">Shared directories</div>
					{#each filesystems as f, i (i)}
						<div class="form-grid fs">
							<label class="field"><span>Host directory</span><input class="input mono" bind:value={f.source} placeholder="/srv/share" /></label>
							<label class="field"><span>Mount tag</span><input class="input mono" bind:value={f.target} placeholder="share" /></label>
							<label class="field">
								<span>Driver</span>
								<select class="input" bind:value={f.driver}><option value="virtiofs" disabled={!opts.caps.virtiofs}>virtiofs</option><option value="9p">9p</option></select>
							</label>
							<button class="btn sm ghost" aria-label="Remove shared directory" onclick={() => filesystems.splice(i, 1)}><Icon name="trash" size={14} /></button>
						</div>
					{/each}
					<button class="btn sm" onclick={() => filesystems.push({ source: '', target: '', driver: opts!.caps.virtiofs ? 'virtiofs' : '9p', readonly: false })}><Icon name="plus" size={14} /> Share a directory</button>
					{/if}
				{:else if steps[step].id === 'review'}
					<dl class="info" style="padding:0 0 1rem">
						<dt>Name</dt><dd class="mono">{name}{title ? ` — ${title}` : ''}</dd>
						<dt>Node</dt><dd>{node?.name} ({opts.caps.arch}, {opts.caps.domainType})</dd>
						<dt>OS</dt><dd>{preset.label}</dd>
						<dt>Install</dt><dd>{source === 'cloud' ? `copy of ${baseName(cloudImage)}` : install === 'iso' ? `ISO ${iso}` : install === 'import' ? 'existing disk, used in place' : install === 'pxe' ? 'network boot' : 'none'}</dd>
						{#if cloudInitOn}<dt>First boot</dt><dd>{ciSummary}</dd>{/if}
						<dt>CPU / memory</dt><dd>{vcpus} vCPU · CPU {cpuMode === 'custom' ? cpuModel : cpuMode} · {memGiB} GiB</dd>
						<dt>Firmware</dt><dd>{firmware === 'efi' ? 'UEFI' : 'BIOS'}{secureBoot ? ' + Secure Boot' : ''}{tpm ? ' + TPM 2.0' : ''} · {machine}</dd>
						<dt>Disks</dt>
						<dd>{#each disks as d, i (i)}<div>{d.mode === 'new' ? `new ${d.sizeGiB} GiB ${d.format} in ${d.pool}` : d.mode === 'copy' ? `${d.sizeGiB} GiB ${d.format} in ${d.pool}, copied from ${baseName(d.source ?? '')}` : d.mode === 'cdrom' ? `CD/DVD ${d.path || '(empty)'}` : d.path}</div>{:else}none{/each}{#if cloudInitOn}<div class="muted">+ cloud-init seed CD ({name || 'vm'}-cidata.iso)</div>{/if}</dd>
						<dt>Network</dt><dd>{#each nics as n, i (i)}<div>{ifaceLabel(n)}</div>{:else}none{/each}</dd>
						<dt>Console</dt><dd>{graphics}{serial || graphics === 'none' ? ' + serial' : ''}</dd>
					</dl>
					<label class="check"><input type="checkbox" bind:checked={start} /> <span>Start the VM after creating it</span></label>
					<label class="check"><input type="checkbox" bind:checked={autostart} /> <span>Start automatically when the host boots</span></label>
					{#if xmlErr}<div class="alert" style="margin-top:1rem">{xmlErr}</div>{/if}
					{#if xml}
						<details class="xml">
							<summary>Domain XML</summary>
							<pre class="mono">{xml}</pre>
						</details>
					{/if}
				{/if}
				{#if cloudInitOn}
					<div hidden={steps[step].id !== 'cloudinit'}>
						<CloudInitStep bind:spec={ciSpec} bind:error={ciErr} vmName={name} {presetId} hasNic={nics.length > 0} {guestAgent} />
					</div>
				{/if}
			</div>
			<footer class="nav">
				{#if stepErr}<span class="err small"><Icon name="alert" size={14} /> {stepErr}</span>{/if}
				<span class="spacer"></span>
				<a class="btn ghost" href="/nodes/{encodeURIComponent(id)}?tab=vms">Cancel</a>
				{#if step > 0}<button class="btn" onclick={() => go(step - 1)}>Back</button>{/if}
				{#if step < steps.length - 1}
					<button class="btn primary" disabled={!!stepErr} onclick={() => go(step + 1)}>Next <Icon name="chevron-right" size={16} /></button>
				{:else}
					<button class="btn primary" disabled={creating || !!xmlErr || !!nameErr} onclick={create}><Icon name="plus" size={16} /> {creating ? 'Creating…' : 'Create VM'}</button>
				{/if}
			</footer>
		</div>

		<aside class="card summary">
			<div class="card-header"><h2 class="card-title">Summary</h2></div>
			<dl class="info">
				<dt>Name</dt><dd class="mono">{name || '–'}</dd>
				<dt>OS</dt><dd>{preset.label}</dd>
				<dt>CPU</dt><dd>{vcpus} vCPU</dd>
				<dt>Memory</dt><dd>{memGiB} GiB</dd>
				<dt>New storage</dt><dd>{totalDisk} GiB</dd>
				<dt>Firmware</dt><dd>{firmware === 'efi' ? 'UEFI' : 'BIOS'}{secureBoot ? ' · SB' : ''}{tpm ? ' · TPM' : ''}</dd>
				<dt>Network</dt><dd>{nics.map(ifaceLabel).join(', ') || 'none'}</dd>
			</dl>
		</aside>
	</div>
{/if}

<style>
	.wizard {
		display: grid;
		grid-template-columns: 13rem minmax(0, 1fr) 16rem;
		gap: 1rem;
		align-items: start;
	}
	.steps ol {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 0.25rem;
		position: sticky;
		top: 5rem;
	}
	.steps button {
		all: unset;
		box-sizing: border-box;
		display: flex;
		align-items: center;
		gap: 0.6rem;
		width: 100%;
		padding: 0.5rem 0.6rem;
		border-radius: var(--radius-sm);
		cursor: pointer;
		color: var(--text-muted);
	}
	.steps button:disabled {
		cursor: default;
		opacity: 0.6;
	}
	.steps button:focus-visible {
		outline: 2px solid var(--accent);
	}
	.steps li.cur button {
		background: var(--accent-soft);
		color: var(--text);
		font-weight: 600;
	}
	.num {
		display: inline-grid;
		place-items: center;
		width: 1.5rem;
		height: 1.5rem;
		border-radius: 50%;
		border: 1px solid var(--border);
		font-size: 0.75rem;
		flex-shrink: 0;
	}
	li.cur .num {
		border-color: var(--accent);
		color: var(--accent);
	}
	li.done .num {
		background: var(--accent);
		border-color: var(--accent);
		color: var(--accent-contrast, #fff);
	}
	.summary {
		position: sticky;
		top: 5rem;
	}
	.nav {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 0.5rem;
		padding: 0.75rem 1rem;
		border-top: 1px solid var(--border);
	}
	.err {
		color: var(--critical);
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
	}
	.small {
		font-size: 0.75rem;
	}
	.os-group {
		margin-bottom: 0.75rem;
	}
	.os-grid {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(11rem, 1fr));
		gap: 0.5rem;
		margin-top: 0.35rem;
	}
	.os,
	.choice {
		all: unset;
		box-sizing: border-box;
		display: flex;
		flex-direction: column;
		gap: 0.15rem;
		padding: 0.6rem 0.75rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		cursor: pointer;
		background: var(--surface);
	}
	.os:hover,
	.choice:hover {
		border-color: color-mix(in oklab, var(--accent) 50%, var(--border));
	}
	.os:focus-visible {
		outline: 2px solid var(--accent);
	}
	.os.on,
	.choice.on {
		border-color: var(--accent);
		background: var(--accent-soft);
	}
	.choices {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(15rem, 1fr));
		gap: 0.5rem;
	}
	.choice {
		flex-direction: row;
		align-items: flex-start;
		gap: 0.6rem;
	}
	.choice span {
		display: flex;
		flex-direction: column;
		gap: 0.15rem;
	}
	.choice input {
		margin-top: 0.2rem;
	}
	.item {
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		padding: 0.75rem;
		margin-bottom: 0.75rem;
	}
	.item-head {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin-bottom: 0.75rem;
	}
	.fs {
		grid-template-columns: 2fr 1fr 1fr auto;
		align-items: end;
	}
	.xml {
		margin-top: 1rem;
	}
	.xml summary {
		cursor: pointer;
		color: var(--text-muted);
	}
	.xml pre {
		max-height: 24rem;
		overflow: auto;
		font-size: 0.75rem;
		padding: 0.75rem;
		background: var(--surface-2);
		border-radius: var(--radius-sm);
	}
	@media (max-width: 1200px) {
		.wizard {
			grid-template-columns: 12rem minmax(0, 1fr);
		}
		.summary {
			display: none;
		}
	}
	@media (max-width: 760px) {
		.wizard {
			grid-template-columns: minmax(0, 1fr);
		}
		.steps {
			min-width: 0;
		}
		.nav .err {
			flex-basis: 100%;
		}
		.steps li.cur .lbl {
			white-space: nowrap;
		}
		.steps ol {
			position: static;
			flex-direction: row;
			overflow-x: auto;
			scrollbar-width: none;
		}
		.steps .lbl {
			display: none;
		}
		.steps li.cur .lbl {
			display: inline;
		}
		.steps button {
			width: auto;
		}
		.fs {
			grid-template-columns: 1fr 1fr;
		}
	}
</style>
