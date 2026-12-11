<script lang="ts">
	import { api, type CPUChoices } from '../api';
	import Icon from '../components/Icon.svelte';

	// The VM's CPU: the host's own (fastest, but only migrates live between
	// identical CPUs), or a named model all nodes can run, so it migrates
	// live between any of them.
	let {
		nodeId,
		machine = '',
		kvm = true,
		mode = $bindable('host-passthrough'),
		model = $bindable('')
	}: { nodeId: string; machine?: string; kvm?: boolean; mode?: string; model?: string } = $props();

	let choices = $state<CPUChoices | null>(null);
	let err = $state('');
	let loading = false;

	async function load() {
		if (choices || loading) return;
		loading = true;
		try {
			choices = await api.cpuModels(nodeId, '', machine);
		} catch (e) {
			err = (e as Error).message;
		}
		loading = false;
	}
	// The node list tells whether the nodes' CPUs differ, which matters for
	// every mode, so load it right away.
	$effect(() => {
		if (kvm && nodeId) load();
	});

	const differ = $derived(new Set(choices?.hosts.map((h) => `${h.vendor}/${h.model}`) ?? []).size > 1);
	const pick = $derived(choices?.choices.find((c) => c.name === model));

	function onMode() {
		if (mode === 'custom' && !model && choices?.recommended) model = choices.recommended;
		if (mode !== 'custom') model = '';
	}
	function label(c: CPUChoices['choices'][number]) {
		const where = c.all ? 'all nodes' : `only ${c.nodes.join(', ')}`;
		return `${c.name} · ${where}${c.name === choices?.recommended ? ' (recommended)' : ''}`;
	}
</script>

<label class="field">
	<span>CPU model</span>
	<select class="input" bind:value={mode} onchange={onMode}>
		{#if kvm}
			<option value="host-passthrough">host-passthrough (fastest)</option>
			<option value="host-model">host-model</option>
			<option value="custom">Named model (live migration)</option>
		{/if}
		<option value="maximum">maximum (emulated)</option>
	</select>
</label>

{#if mode === 'custom'}
	<label class="field">
		<span>Named model</span>
		{#if choices}
			<select class="input mono" bind:value={model}>
				{#if model && !pick}<option value={model}>{model} · not usable on this node</option>{/if}
				{#each choices.choices as c (c.name)}<option value={c.name}>{label(c)}</option>{/each}
			</select>
		{:else if err}
			<input class="input mono" bind:value={model} placeholder="e.g. IvyBridge-IBRS" />
			<small class="warn-text">Couldn't list the models ({err}); type one.</small>
		{:else}
			<select class="input" disabled><option>Reading the CPUs of every node…</option></select>
		{/if}
	</label>
{/if}

{#if choices && kvm}
	<div class="cpu-note">
		<small class="muted">
			CPUs: {choices.hosts.map((h) => `${h.node} ${h.model}`).join(' · ')}{choices.unknown?.length ? ` · couldn't read ${choices.unknown.join(', ')}` : ''}
		</small>
		{#if mode === 'custom' && pick && !pick.all}
			<small class="warn-text"><Icon name="alert" size={13} /> Only {pick.nodes.join(', ')} can run {model}; the VM can't move to the other nodes.{choices.recommended ? ` ${choices.recommended} runs on all of them.` : ''}</small>
		{:else if differ && (mode === 'host-passthrough' || mode === 'host-model')}
			<small class="warn-text">
				<Icon name="alert" size={13} /> The nodes have different CPUs, so a running VM with {mode} can't migrate live between them (shut-off VMs can still move).
				{#if choices.recommended}Choose the named model {choices.recommended} to keep live migration.{/if}
			</small>
		{/if}
	</div>
{/if}

<style>
	.cpu-note {
		grid-column: 1 / -1;
		display: grid;
		gap: 0.25rem;
		margin-top: -0.25rem;
	}
	.warn-text {
		display: inline-flex;
		gap: 0.3rem;
		align-items: flex-start;
		color: var(--warning-text, var(--warning));
	}
</style>
