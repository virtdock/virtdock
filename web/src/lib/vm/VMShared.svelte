<script lang="ts">
	import { hostApi, vmApi, type FilesystemSpec, type Pool, type VMFilesystem } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Dialog from '../components/Dialog.svelte';
	import Icon from '../components/Icon.svelte';
	import { change, isRunning, type VMProps } from './util';
	import { session } from '../stores/session.svelte';
	const admin = $derived(session.can('admin'));

	let { node, vm, reload }: VMProps = $props();
	const cfg = $derived(vm.next ?? vm);

	const columns: Column<VMFilesystem>[] = [
		{ key: 'source', label: 'Source', primary: true },
		{ key: 'target', label: 'Mount tag' },
		{ key: 'driver', label: 'Driver' },
		{ key: 'mount', label: 'Mount in the guest' },
		{ key: 'actions', label: 'Actions', actions: true }
	];

	let open = $state(false);
	let spec = $state<FilesystemSpec>({ source: '', target: '', driver: 'virtiofs', readonly: false });

	// Storage pools mounted on the host (a folder, a disk, an NFS share) can
	// be shared too: libvirt mounts them at boot, so the VM finds them.
	let pools = $state<Pool[]>([]);
	// By ID: node is a new object after every background reload.
	const nodeId = $derived(node.id);
	$effect(() => {
		hostApi.pools(nodeId).then(
			(ps) => (pools = ps.filter((p) => ['dir', 'fs', 'netfs'].includes(p.type) && p.path)),
			() => (pools = [])
		);
	});
	let from = $state<'pool' | 'dir'>('dir');
	let poolName = $state('');
	let subdir = $state('');
	const pool = $derived(pools.find((p) => p.name === poolName));
	const cleanSub = $derived(subdir.split('/').filter((x) => x && x !== '.').join('/'));
	const badSub = $derived(subdir.split('/').includes('..'));
	const source = $derived(from === 'pool' ? (pool ? pool.path.replace(/\/+$/, '') + (cleanSub ? '/' + cleanSub : '') : '') : spec.source);
	const poolLabel = (p: Pool) => (p.type === 'netfs' ? `NFS ${p.source ?? ''}` : p.type === 'fs' ? `disk ${p.source ?? ''}` : p.path);
	// The pool a shared directory is in, for the table.
	const poolOf = (dir: string) =>
		pools.filter((p) => dir === p.path || dir.startsWith(p.path.replace(/\/+$/, '') + '/')).sort((a, b) => b.path.length - a.path.length)[0];

	function openDialog() {
		spec = { source: '', target: '', driver: 'virtiofs', readonly: false };
		from = pools.length ? 'pool' : 'dir';
		poolName = pools.find((p) => p.type === 'netfs')?.name ?? pools[0]?.name ?? '';
		subdir = '';
		open = true;
	}
	$effect(() => {
		// Suggest a tag from the directory name.
		const base = source.split('/').filter(Boolean).pop();
		if (base && !spec.target) spec.target = base.replace(/[^A-Za-z0-9_.-]/g, '').slice(0, 36);
	});
	async function add() {
		const ok = await change(() => vmApi.addFS(node.id, vm.name, { ...spec, source }), 'Shared directory added', reload);
		if (ok) open = false;
	}
	const mountCmd = (f: VMFilesystem) =>
		f.driver === 'virtiofs' ? `mount -t virtiofs ${f.target} /mnt/${f.target}` : `mount -t 9p -o trans=virtio,version=9p2000.L ${f.target} /mnt/${f.target}`;
</script>

<div class="card">
	<div class="card-header">
		<h2 class="card-title">Shared directories</h2>
		<span class="spacer"></span>
		{#if admin}<button class="btn sm primary" onclick={openDialog}><Icon name="plus" size={14} /> Share directory</button>{/if}
	</div>
	<DataTable rows={cfg.filesystems} {columns} key={(f) => f.target} caption="Shared directories" empty="No directories are shared with this VM.">
		{#snippet cell(f, c)}
			{#if c.key === 'source'}<span class="mono">{f.source}</span>{#if f.readonly} <span class="badge">read-only</span>{/if}
				{@const p = poolOf(f.source)}{#if p}<div class="muted small">in pool {p.name}{p.type === 'netfs' ? ` (NFS ${p.source ?? ''})` : ''}</div>{/if}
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

<Dialog bind:open title="Share a directory">
	<div class="modes" role="tablist" aria-label="What to share">
		<button role="tab" class="btn sm" class:primary={from === 'pool'} aria-selected={from === 'pool'} onclick={() => (from = 'pool')}>
			<Icon name="database" size={14} /> From a storage pool
		</button>
		<button role="tab" class="btn sm" class:primary={from === 'dir'} aria-selected={from === 'dir'} onclick={() => (from = 'dir')}>
			<Icon name="folder" size={14} /> A host directory
		</button>
	</div>
	{#if from === 'pool'}
		{#if pools.length}
			<div class="form-grid">
				<label class="field">
					<span>Storage pool</span>
					<select class="input" bind:value={poolName}>
						{#each pools as p (p.name)}<option value={p.name}>{p.name} — {poolLabel(p)}</option>{/each}
					</select>
				</label>
				<label class="field">
					<span>Folder in it <small>(optional)</small></span>
					<input class="input mono" bind:value={subdir} placeholder="films" autocapitalize="off" spellcheck="false" />
				</label>
			</div>
			{#if source}<p class="muted small">Shares <code>{source}</code>{cleanSub ? ' (the folder must exist)' : ''}.</p>{/if}
			{#if badSub}<div class="alert">The folder can't contain <code>..</code>.</div>{/if}
			{#if pool && !pool.active}
				<div class="alert">{pool.name} isn't mounted now: start it under Storage, or the VM won't start.</div>
			{:else if pool && !pool.autostart}
				<div class="alert">{pool.name} isn't mounted at boot: turn on its autostart under Storage, or the VM can't start after the host reboots.</div>
			{/if}
			{#if pool?.type === 'netfs'}
				<p class="muted small">
					Files the VM writes as root are written as root on the NAS: with the export's default <code>root_squash</code> they become
					<code>nobody</code>'s, or root can't write at all. Write as a normal user in the VM, or export with <code>no_root_squash</code>.
				</p>
			{/if}
		{:else}
			<p class="muted">
				This node has no storage pool with a folder. Add an NFS share (or a folder or disk) as a pool under
				<a href="/nodes/{node.id}?tab=storage">Storage</a>: the host mounts it at boot, and you can share it here.
			</p>
		{/if}
	{:else}
		<label class="field"><span>Host directory</span><input class="input mono" bind:value={spec.source} placeholder="/srv/share" /></label>
	{/if}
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
	<details class="other">
		<summary class="muted small">S3, Ceph, SMB or other storage?</summary>
		<p class="muted small">
			QEMU shares only what the host has mounted. Mount it on the host (<code>rclone mount</code> or <code>s3fs</code> for S3,
			<code>mount -t ceph</code> for CephFS, <code>mount -t cifs</code> for SMB) at boot, and share the mount point as a host directory. Or
			mount it inside the VM itself: that needs nothing on the host, and the VM can move to another node freely.
		</p>
	</details>
	{#snippet footer()}
		<button class="btn" onclick={() => (open = false)}>Cancel</button>
		<button class="btn primary" disabled={!source.startsWith('/') || !spec.target || badSub} onclick={add}>Share</button>
	{/snippet}
</Dialog>

<style>
	.modes {
		display: flex;
		gap: 0.4rem;
		flex-wrap: wrap;
		margin-bottom: 1rem;
	}
	.other {
		margin-top: 0.75rem;
	}
	.other summary {
		cursor: pointer;
	}
	.small {
		font-size: 0.75rem;
		overflow-wrap: anywhere;
	}
</style>
