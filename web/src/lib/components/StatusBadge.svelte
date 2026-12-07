<script lang="ts">
	import Icon from './Icon.svelte';

	// Status is always conveyed with icon + label, never colour alone.
	let { status, label }: { status: string; label?: string } = $props();

	const map: Record<string, { icon: string; cls: string; text: string }> = {
		online: { icon: 'circle-check', cls: 'good', text: 'Online' },
		running: { icon: 'play', cls: 'good', text: 'Running' },
		connecting: { icon: 'loader', cls: 'warning', text: 'Connecting' },
		paused: { icon: 'pause', cls: 'warning', text: 'Paused' },
		pmsuspended: { icon: 'pause', cls: 'warning', text: 'Suspended' },
		shutdown: { icon: 'loader', cls: 'warning', text: 'Shutting down' },
		shutoff: { icon: 'stop', cls: 'neutral', text: 'Shut off' },
		blocked: { icon: 'alert', cls: 'serious', text: 'Blocked' },
		crashed: { icon: 'circle-x', cls: 'critical', text: 'Crashed' },
		error: { icon: 'circle-x', cls: 'critical', text: 'Error' },
		running_job: { icon: 'loader', cls: 'warning', text: 'Running' },
		done: { icon: 'circle-check', cls: 'good', text: 'Done' },
		failed: { icon: 'circle-x', cls: 'critical', text: 'Failed' }
	};
	const s = $derived(map[status] ?? { icon: 'info', cls: 'neutral', text: status });
</script>

<span class="status {s.cls}">
	<Icon name={s.icon} size={14} class={s.icon === 'loader' ? 'spin' : ''} />
	{label ?? s.text}
</span>

<style>
	.status {
		display: inline-flex;
		align-items: center;
		gap: 0.3rem;
		padding: 0.1rem 0.5rem 0.1rem 0.4rem;
		font-size: 0.75rem;
		font-weight: 500;
		border-radius: 999px;
		white-space: nowrap;
		border: 1px solid transparent;
		color: var(--text);
	}
	.good {
		background: color-mix(in oklab, var(--good) 14%, transparent);
		border-color: color-mix(in oklab, var(--good) 35%, transparent);
	}
	.good :global(.icon) {
		color: var(--good-text);
	}
	.warning {
		background: color-mix(in oklab, var(--warning) 14%, transparent);
		border-color: color-mix(in oklab, var(--warning) 40%, transparent);
	}
	.warning :global(.icon) {
		color: var(--warning);
	}
	:global([data-theme='light']) .warning :global(.icon) {
		color: #9a6500;
	}
	.serious {
		background: color-mix(in oklab, var(--serious) 14%, transparent);
		border-color: color-mix(in oklab, var(--serious) 40%, transparent);
	}
	.critical {
		background: color-mix(in oklab, var(--critical) 14%, transparent);
		border-color: color-mix(in oklab, var(--critical) 40%, transparent);
	}
	.critical :global(.icon) {
		color: var(--critical-text);
	}
	.neutral {
		background: var(--surface-2);
		border-color: var(--border);
		color: var(--text-muted);
	}
</style>
