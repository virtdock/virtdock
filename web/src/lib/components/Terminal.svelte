<script lang="ts">
	import '@xterm/xterm/css/xterm.css';
	import { theme } from '../stores/theme.svelte';
	import Icon from './Icon.svelte';

	// Either a node id (host shell) or a WebSocket URL of any PTY endpoint.
	let { nodeId, url, label = 'Connected' }: { nodeId?: string; url?: string; label?: string } = $props();
	const wsBase = $derived(
		url ?? `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/api/nodes/${encodeURIComponent(nodeId ?? '')}/terminal`
	);

	let host = $state<HTMLDivElement>();
	let status = $state<'connecting' | 'open' | 'closed'>('connecting');
	let reconnectKey = $state(0);

	function cssVar(name: string) {
		return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
	}

	$effect(() => {
		void reconnectKey; // re-run on reconnect
		if (!host) return;
		const el = host;
		status = 'connecting';
		let disposed = false;
		let cleanup = () => {};

		(async () => {
			// Loaded lazily: keeps xterm out of the main bundle.
			const [{ Terminal }, { FitAddon }, { WebLinksAddon }] = await Promise.all([
				import('@xterm/xterm'),
				import('@xterm/addon-fit'),
				import('@xterm/addon-web-links')
			]);
			if (disposed) return;

			const term = new Terminal({
				cursorBlink: true,
				fontFamily: cssVar('--mono') || 'monospace',
				fontSize: window.innerWidth < 640 ? 12 : 13,
				scrollback: 5000,
				allowProposedApi: false
			});
			const fit = new FitAddon();
			term.loadAddon(fit);
			term.loadAddon(new WebLinksAddon());
			term.open(el);

			const applyTheme = () => {
				term.options.theme = {
					background: cssVar('--surface'),
					foreground: cssVar('--text'),
					cursor: cssVar('--accent'),
					selectionBackground: cssVar('--accent') + '55'
				};
			};
			applyTheme();
			const stopTheme = $effect.root(() => {
				$effect(() => {
					void theme.resolved;
					void theme.scheme;
					queueMicrotask(applyTheme);
				});
			});
			fit.fit();

			const ws = new WebSocket(`${wsBase}?cols=${term.cols}&rows=${term.rows}`);
			ws.binaryType = 'arraybuffer';
			const enc = new TextEncoder();
			ws.onopen = () => {
				status = 'open';
				term.focus();
			};
			ws.onmessage = (e) => term.write(typeof e.data === 'string' ? e.data : new Uint8Array(e.data));
			ws.onclose = () => {
				if (disposed) return;
				status = 'closed';
				term.write('\r\n\x1b[2m[session closed]\x1b[0m\r\n');
			};
			const onData = term.onData((d) => ws.readyState === WebSocket.OPEN && ws.send(enc.encode(d)));
			const onResize = term.onResize(({ cols, rows }) => {
				if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify({ type: 'resize', cols, rows }));
			});
			const ro = new ResizeObserver(() => {
				try {
					fit.fit();
				} catch {
					/* hidden */
				}
			});
			ro.observe(el);

			cleanup = () => {
				ro.disconnect();
				onData.dispose();
				onResize.dispose();
				stopTheme();
				ws.close();
				term.dispose();
			};
		})();

		return () => {
			disposed = true;
			cleanup();
		};
	});
</script>

<div class="term-wrap">
	<div class="bar">
		<span class="dot {status}"></span>
		<span class="muted">{status === 'open' ? label : status === 'connecting' ? 'Connecting…' : 'Disconnected'}</span>
		<span class="spacer"></span>
		{#if status === 'closed'}
			<button class="btn sm" onclick={() => reconnectKey++}><Icon name="refresh" size={14} /> Reconnect</button>
		{/if}
	</div>
	{#key reconnectKey}
		<div class="term" bind:this={host}></div>
	{/key}
</div>

<style>
	.term-wrap {
		display: flex;
		flex-direction: column;
		height: min(70dvh, 40rem);
		min-height: 18rem;
	}
	.bar {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		padding: 0.5rem 0.75rem;
		border-bottom: 1px solid var(--border);
		font-size: 0.8125rem;
	}
	.dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--warning);
	}
	.dot.open {
		background: var(--good);
	}
	.dot.closed {
		background: var(--critical);
	}
	.term {
		flex: 1;
		min-height: 0;
		padding: 0.5rem;
		background: var(--surface);
	}
	.term :global(.xterm) {
		height: 100%;
	}
</style>
