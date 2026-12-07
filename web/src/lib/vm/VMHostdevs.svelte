<script lang="ts">
	import { untrack } from 'svelte';
	import { hostApi, vmApi, type HostDevice, type VMHostdev } from '../api';
	import DataTable, { type Column } from '../components/DataTable.svelte';
	import Icon from '../components/Icon.svelte';
	import { change, type VMProps } from './util';
	import { session } from '../stores/session.svelte';
	const admin = $derived(session.can('admin'));

	let { node, vm, reload }: VMProps = $props();
	const cfg = $derived(vm.next ?? vm);

	let devices = $state<HostDevice[]>([]);
	let error = $state('');
	let kind = $state<'pci' | 'usb'>('usb');
	async function load() {
		try {
			devices = await hostApi.devices(node.id);
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
	}
	const attached = $derived(cfg.hostdevs.map((h) => h.id).join());
	$effect(() => {
		void attached;
		untrack(load);
	});

	const byId = $derived(new Map(devices.map((d) => [d.type === 'pci' ? `pci_${d.address}` : `usb_${d.vendorId}_${d.productId}`, d])));
	const attachedCols: Column<VMHostdev>[] = [
		{ key: 'dev', label: 'Device', primary: true },
		{ key: 'addr', label: 'Address' },
		{ key: 'actions', label: 'Actions', actions: true }
	];
	const availCols: Column<HostDevice>[] = [
		{ key: 'dev', label: 'Device', primary: true, sort: (d) => d.product },
		{ key: 'addr', label: 'Address', sort: (d) => d.address },
		{ key: 'group', label: 'IOMMU group', sort: (d) => d.iommuGroup },
		{ key: 'driver', label: 'Driver' },
		{ key: 'actions', label: 'Actions', actions: true }
	];
	const avail = $derived(devices.filter((d) => d.type === kind));
	const groupMates = (d: HostDevice) => devices.filter((x) => x.type === 'pci' && x.iommuGroup === d.iommuGroup && x.id !== d.id && d.iommuGroup >= 0);
</script>

<div class="grid">
	<div class="card">
		<div class="card-header"><h2 class="card-title">Attached to {vm.name}</h2></div>
		<DataTable rows={cfg.hostdevs} columns={attachedCols} key={(h) => h.id} caption="Attached host devices" empty="No host devices are passed through.">
			{#snippet cell(h, c)}
				{@const d = byId.get(h.id)}
				{#if c.key === 'dev'}
					<span class="badge">{h.type}</span> {d ? `${d.vendor} ${d.product}` : `${h.vendor ?? ''} ${h.product ?? ''}`}
				{:else if c.key === 'addr'}<span class="mono">{h.address || `${h.vendor}:${h.product}`}</span>
				{:else if c.key === 'actions' && admin}
					<button class="btn sm danger" onclick={() => change(() => vmApi.removeHostdev(node.id, vm.name, h.id), 'Device detached', reload)}><Icon name="x" size={14} /> Detach</button>
				{/if}
			{/snippet}
		</DataTable>
	</div>

	<div class="card">
		<div class="card-header">
			<h2 class="card-title">Host devices</h2>
			<span class="spacer"></span>
			<div class="seg" role="radiogroup" aria-label="Device type">
				<button role="radio" aria-checked={kind === 'usb'} class:on={kind === 'usb'} onclick={() => (kind = 'usb')}><Icon name="usb" size={14} /> USB</button>
				<button role="radio" aria-checked={kind === 'pci'} class:on={kind === 'pci'} onclick={() => (kind = 'pci')}><Icon name="chip" size={14} /> PCI</button>
			</div>
		</div>
		{#if error}<div class="alert" style="margin:1rem">{error}</div>{/if}
		<DataTable rows={avail} columns={availCols} key={(d) => d.id} search={(d) => `${d.vendor} ${d.product} ${d.address}`} caption="Host devices" empty="No {kind.toUpperCase()} devices found.">
			{#snippet cell(d, c)}
				{#if c.key === 'dev'}
					<strong>{d.product || d.productId}</strong>
					<div class="muted small">{d.vendor} · {d.vendorId}:{d.productId}</div>
				{:else if c.key === 'addr'}<span class="mono">{d.address}</span>
				{:else if c.key === 'group'}
					{#if d.type === 'pci'}
						{d.iommuGroup >= 0 ? d.iommuGroup : 'none'}
						{#if groupMates(d).length}<div class="muted small" title={groupMates(d).map((x) => x.product).join(', ')}>shared with {groupMates(d).length} device(s)</div>{/if}
					{:else}–{/if}
				{:else if c.key === 'driver'}{d.driver ?? '–'}
				{:else if c.key === 'actions'}
					{#if d.usedBy}
						<span class="muted">used by {#if d.usedBy === vm.name}this VM{:else}<a href="/nodes/{encodeURIComponent(node.id)}/vms/{encodeURIComponent(d.usedBy)}?tab=devices">{d.usedBy}</a>{/if}</span>
					{:else if admin}
						<button class="btn sm" onclick={() => change(() => vmApi.addHostdev(node.id, vm.name, d.id), `Attached ${d.product}`, reload)}><Icon name="link" size={14} /> Attach</button>
					{/if}
				{/if}
			{/snippet}
		</DataTable>
	</div>
</div>
{#if kind === 'pci'}
	<p class="hint">PCI passthrough needs the IOMMU enabled (<code>intel_iommu=on</code> / <code>amd_iommu=on</code>). All devices in an IOMMU group must be given to the same VM. libvirt binds the device to <code>vfio-pci</code> while the VM runs; the host loses access to it.</p>
{/if}

<style>
	.small {
		font-size: 0.75rem;
	}
</style>
