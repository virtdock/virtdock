<script lang="ts">
	import Icon from '../components/Icon.svelte';

	let { url, name }: { url: string; name: string } = $props();

	let screen = $state<HTMLDivElement>();
	let wrap = $state<HTMLDivElement>();
	let kb = $state<HTMLTextAreaElement>();
	let status = $state<'connecting' | 'connected' | 'disconnected' | 'password'>('connecting');
	let reason = $state('');
	let scale = $state(true);
	let password = $state('');
	let key = $state(0);
	// eslint-disable-next-line @typescript-eslint/no-explicit-any
	let rfb: any = null;

	$effect(() => {
		void key;
		if (!screen) return;
		const el = screen;
		let disposed = false;
		status = 'connecting';
		reason = '';
		(async () => {
			const { default: RFB } = await import('@novnc/novnc');
			if (disposed) return;
			const r = new RFB(el, url, { wsProtocols: ['binary'] });
			r.scaleViewport = scale;
			r.resizeSession = false;
			r.background = 'transparent';
			r.addEventListener('connect', () => {
				status = 'connected';
				r.focus();
			});
			r.addEventListener('disconnect', (e: Event) => {
				const clean = (e as CustomEvent).detail?.clean;
				status = 'disconnected';
				reason = clean ? '' : 'The connection was lost or refused.';
			});
			r.addEventListener('credentialsrequired', () => (status = 'password'));
			r.addEventListener('securityfailure', (e: Event) => {
				reason = (e as CustomEvent).detail?.reason ?? 'Authentication failed';
			});
			rfb = r;
		})();
		return () => {
			disposed = true;
			try {
				rfb?.disconnect();
			} catch {
				/* already closed */
			}
			rfb = null;
		};
	});

	$effect(() => {
		if (rfb) rfb.scaleViewport = scale;
	});

	function fullscreen() {
		if (document.fullscreenElement) document.exitFullscreen();
		else wrap?.requestFullscreen?.();
	}

	// Combos that the browser or OS would otherwise swallow.
	const XK = { Control_L: 0xffe3, Alt_L: 0xffe9, Delete: 0xffff, BackSpace: 0xff08, Return: 0xff0d, Tab: 0xff09, Escape: 0xff1b, F1: 0xffbe };
	function combo(keys: number[]) {
		if (!rfb) return;
		for (const k of keys) rfb.sendKey(k, null, true);
		for (const k of [...keys].reverse()) rfb.sendKey(k, null, false);
		rfb.focus();
	}
	const ctrlAltF = (n: number) => combo([XK.Control_L, XK.Alt_L, XK.F1 + n - 1]);

	// On-screen keyboard for touch devices: type into a hidden textarea and
	// forward characters as keysyms.
	function onKbInput(e: Event) {
		const t = e.target as HTMLTextAreaElement;
		for (const ch of t.value) {
			const cp = ch.codePointAt(0)!;
			const sym = ch === '\n' ? XK.Return : cp < 0x100 ? cp : 0x01000000 | cp;
			rfb?.sendKey(sym, null);
		}
		t.value = '';
	}
	function onKbKey(e: KeyboardEvent) {
		const map: Record<string, number> = { Backspace: XK.BackSpace, Enter: XK.Return, Tab: XK.Tab, Escape: XK.Escape };
		if (map[e.key]) {
			e.preventDefault();
			rfb?.sendKey(map[e.key], null);
		}
	}
	async function paste() {
		try {
			const text = await navigator.clipboard.readText();
			if (!text || !rfb) return;
			// Type it: works without a clipboard agent in the guest.
			for (const ch of text) {
				const cp = ch.codePointAt(0)!;
				rfb.sendKey(ch === '\n' ? XK.Return : cp < 0x100 ? cp : 0x01000000 | cp, null);
			}
		} catch {
			/* permission denied */
		}
	}
</script>

<div class="vnc" bind:this={wrap}>
	<div class="bar">
		<span class="dot {status}"></span>
		<span class="muted status">{status === 'connected' ? name : status === 'connecting' ? 'Connecting…' : status === 'password' ? 'Password required' : 'Disconnected'}</span>
		<span class="spacer"></span>
		<button class="btn sm" disabled={status !== 'connected'} onclick={() => rfb?.sendCtrlAltDel()} title="Send Ctrl+Alt+Del"><Icon name="keyboard" size={14} /> <span class="lbl">Ctrl+Alt+Del</span></button>
		<select class="input sm" aria-label="Send key combination" disabled={status !== 'connected'} onchange={(e) => { const v = (e.target as HTMLSelectElement).value; if (v) ctrlAltF(+v); (e.target as HTMLSelectElement).value = ''; }}>
			<option value="">Keys…</option>
			{#each [1, 2, 3, 4, 5, 6, 7] as n (n)}<option value={n}>Ctrl+Alt+F{n}</option>{/each}
		</select>
		<button class="btn sm" disabled={status !== 'connected'} onclick={paste} title="Type the clipboard contents into the VM"><Icon name="copy" size={14} /> <span class="lbl">Paste</span></button>
		<button class="btn sm touch" disabled={status !== 'connected'} onclick={() => kb?.focus()} title="On-screen keyboard"><Icon name="keyboard" size={14} /></button>
		<label class="check sm"><input type="checkbox" bind:checked={scale} /> <span>Scale</span></label>
		<button class="btn sm icon" onclick={fullscreen} aria-label="Full screen" title="Full screen"><Icon name="maximize" size={14} /></button>
		{#if status === 'disconnected'}
			<button class="btn sm" onclick={() => key++}><Icon name="refresh" size={14} /> Reconnect</button>
		{/if}
	</div>
	{#if status === 'password'}
		<form class="pw" onsubmit={(e) => { e.preventDefault(); rfb?.sendCredentials({ password }); status = 'connecting'; }}>
			<input class="input" type="password" placeholder="VNC password" bind:value={password} autocomplete="off" />
			<button class="btn primary">Connect</button>
		</form>
	{/if}
	{#if reason}<div class="alert" style="margin:.5rem">{reason}</div>{/if}
	{#key key}
		<div class="screen" bind:this={screen}></div>
	{/key}
	<textarea bind:this={kb} class="kb" aria-label="Keyboard input for the VM" autocapitalize="off" autocomplete="off" spellcheck="false" oninput={onKbInput} onkeydown={onKbKey}></textarea>
</div>

<style>
	.vnc {
		display: flex;
		flex-direction: column;
		height: min(75dvh, 48rem);
		min-height: 18rem;
		background: var(--surface);
		position: relative;
	}
	.vnc:fullscreen {
		height: 100dvh;
	}
	.bar {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 0.4rem;
		padding: 0.45rem 0.75rem;
		border-bottom: 1px solid var(--border);
		font-size: 0.8125rem;
	}
	.status {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		max-width: 12rem;
	}
	.input.sm {
		width: auto;
		padding: 0.15rem 0.4rem;
		min-height: 0;
		height: 1.75rem;
		font-size: 0.75rem;
	}
	.check.sm {
		margin: 0;
		font-size: 0.75rem;
	}
	.dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--warning);
		flex-shrink: 0;
	}
	.dot.connected {
		background: var(--good);
	}
	.dot.disconnected {
		background: var(--critical);
	}
	.screen {
		flex: 1;
		min-height: 0;
		background: #000;
		overflow: hidden;
	}
	.pw {
		display: flex;
		gap: 0.5rem;
		padding: 0.75rem;
	}
	.kb {
		position: absolute;
		left: -9999px;
		width: 1px;
		height: 1px;
		opacity: 0;
	}
	.touch {
		display: none;
	}
	@media (pointer: coarse) {
		.touch {
			display: inline-flex;
		}
	}
	@media (max-width: 640px) {
		.lbl {
			display: none;
		}
	}
</style>
