<script lang="ts">
	import { vmApi, type FilesystemSpec, type VMFilesystem } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Dialog from '../components/Dialog.svelte';
	import Icon from '../components/Icon.svelte';
	import { change, isRunning, type VMProps } from './util';
	import { session } from '../stores/session.svelte';
	const admin = $derived(session.can('admin'));

	let { node, vm, reload }: VMProps = $props();
	const cfg = $derived(vm.next ?? vm);

	const columns: Column<VMFilesystem>[] = [
		{ key: 'source', label: 'Host directory', primary: true },
		{ key: 'target', label: 'Mount tag' },
		{ key: 'driver', label: 'Driver' },
		{ key: 'mount', label: 'Mount in the guest' },
		{ key: 'actions', label: 'Actions', actions: true }
	];

	let open = $state(false);
	let spec = $state<FilesystemSpec>({ source: '', target: '', driver: 'virtiofs', readonly: false });
	$effect(() => {
		// Suggest a tag from the directory name.
		const base = spec.source.split('/').filter(Boolean).pop();
		if (base && !spec.target) spec.target = base.replace(/[^A-Za-z0-9_.-]/g, '').slice(0, 36);
	});
	async function add() {
		const ok = await change(() => vmApi.addFS(node.id, vm.name, spec), 'Shared directory added', reload);
		if (ok) open = false;
	}
	const mountCmd = (f: VMFilesystem) =>
		f.driver === 'virtiofs' ? `mount -t virtiofs ${f.target} /mnt/${f.target}` : `mount -t 9p -o trans=virtio,version=9p2000.L ${f.target} /mnt/${f.target}`;
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Shared directories</h2>
		<span class="spacer"></span>
		{#if admin}<button class="btn sm primary" onclick={() => { spec = { source: '', target: '', driver: 'virtiofs', readonly: false }; open = true; }}><Icon name="plus" size={14} /> Share directory</button>{/if}
	</div>
	<DataTable rows={cfg.filesystems} {columns} key={(f) => f.target} caption="Shared directories" empty="No host directories are shared with this VM.">
		{#snippet cell(f, c)}
			{#if c.key === 'source'}<span class="mono">{f.source}</span>{#if f.readonly} <span class="badge">read-only</span>{/if}
			{:else if c.key === 'target'}<span class="mono">{f.target}</span>
			{:else if c.key === 'driver'}{f.driver}
			{:else if c.key === 'mount'}<code class="mono small">{mountCmd(f)}</code>
			{:else if c.key === 'actions' && admin}
				<button class="btn sm danger" onclick={() => change(() => vmApi.removeFS(node.id, vm.name, f.target), 'Shared directory removed', reload)}><Icon name="trash" size={14} /> Remove</button>
			{/if}
		{/snippet}
	</DataTable>
</div>
<p class="hint">Shared directories cannot be hot-plugged: changes apply the next time the VM starts{isRunning(vm.state) ? ' (shut it down, then start it)' : ''}. virtiofs is fast and needs <code>virtiofsd</code> on the host; virtdock enables the shared memory it requires.</p>

<Dialog bind:open title="Share a host directory">
	<label class="field"><span>Host directory</span><input class="input mono" bind:value={spec.source} placeholder="/srv/share" /></label>
	<div class="form-grid">
		<label class="field"><span>Mount tag</span><input class="input mono" bind:value={spec.target} placeholder="share" maxlength="36" /></label>
		<label class="field">
			<span>Driver</span>
			<select class="input" bind:value={spec.driver}>
				<option value="virtiofs">virtiofs (recommended)</option>
				<option value="9p">9p (works without virtiofsd)</option>
			</select>
		</label>
	</div>
	<label class="check"><input type="checkbox" bind:checked={spec.readonly} /> <span>Read-only</span></label>
	{#snippet footer()}
		<button class="btn" onclick={() => (open = false)}>Cancel</button>
		<button class="btn primary" disabled={!spec.source.startsWith('/') || !spec.target} onclick={add}>Share</button>
	{/snippet}
</Dialog>

<style>
	.small {
		font-size: 0.75rem;
		overflow-wrap: anywhere;
	}
</style>
