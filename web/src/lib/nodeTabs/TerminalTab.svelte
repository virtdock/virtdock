<script lang="ts">
	import type { NodeSummary } from '../api';
	import Terminal from '../components/Terminal.svelte';

	let { node }: { node: NodeSummary } = $props();
</script>

<div class="card" style="overflow:hidden">
	{#key node.id}
		<Terminal nodeId={node.id} />
	{/key}
</div>
