<script lang="ts" module>
	// Minimal stroke icon set in the style of Tabler Icons (24x24, 2px stroke).
	// Plugins can reference any of these names.
	export const icons: Record<string, string> = {
		dashboard: 'M4 4h6v8H4zM14 4h6v5h-6zM14 13h6v7h-6zM4 16h6v4H4z',
		server: 'M4 4h16v6H4zM4 14h16v6H4zM8 7h.01M8 17h.01',
		vm: 'M3 5h18v11H3zM8 20h8M12 16v4',
		settings:
			'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z',
		logout: 'M14 8V6a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h7a2 2 0 0 0 2-2v-2M9 12h12l-3-3M18 15l3-3',
		menu: 'M4 6h16M4 12h16M4 18h16',
		bell: 'M10 5a2 2 0 1 1 4 0 7 7 0 0 1 4 6v3a4 4 0 0 0 2 3H4a4 4 0 0 0 2-3v-3a7 7 0 0 1 4-6M9 17v1a3 3 0 0 0 6 0v-1',
		x: 'M18 6 6 18M6 6l12 12',
		sun: 'M12 16a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM3 12h1M20 12h1M12 3v1M12 20v1M5.6 5.6l.7.7M17.7 17.7l.7.7M5.6 18.4l.7-.7M17.7 6.3l.7-.7',
		moon: 'M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9z',
		terminal: 'M5 7l5 5-5 5M12 19h7',
		power: 'M7 6a7.75 7.75 0 1 0 10 0M12 4v8',
		refresh: 'M20 11A8.1 8.1 0 0 0 4.5 9M4 5v4h4M4 13a8.1 8.1 0 0 0 15.5 2M20 19v-4h-4',
		play: 'M7 4v16l13-8z',
		stop: 'M6 6h12v12H6z',
		pause: 'M6 5h4v14H6zM14 5h4v14h-4z',
		migrate: 'M7 10h14l-4-4M17 14H3l4 4',
		plus: 'M12 5v14M5 12h14',
		trash: 'M4 7h16M10 11v6M14 11v6M5 7l1 12a2 2 0 0 0 2 2h8a2 2 0 0 0 2-2l1-12M9 7V4a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v3',
		alert: 'M12 9v4M12 17h.01M10.3 3.9 1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0z',
		check: 'M5 12l5 5L20 7',
		'circle-check': 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM9 12l2 2 4-4',
		'circle-x': 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM10 10l4 4m0-4-4 4',
		info: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 8h.01M11 12h1v4h1',
		loader: 'M12 3a9 9 0 1 0 9 9',
		cpu: 'M5 5h14v14H5zM9 9h6v6H9zM3 10h2M3 14h2M10 3v2M14 3v2M21 10h-2M21 14h-2M14 21v-2M10 21v-2',
		memory: 'M3 7h18v10H3zM7 7v10M11 7v10M15 7v10M7 20v-3M17 20v-3',
		activity: 'M3 12h4l3 8 4-16 3 8h4',
		network: 'M12 3v6M5 21v-4h14v4M12 13v4M9 9h6v4H9z',
		placement: 'M3 5h7v7H3zM14 12h7v7h-7zM6.5 15v2a2 2 0 0 0 2 2h3M17.5 9V7a2 2 0 0 0-2-2h-3',
		clock: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 7v5l3 3',
		'chevron-right': 'M9 6l6 6-6 6',
		'chevron-left': 'M15 6l-6 6 6 6',
		upload: 'M12 15V3M7 8l5-5 5 5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4',
		download: 'M12 3v12M7 10l5 5 5-5M4 15v4a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-4',
		'chevron-down': 'M6 9l6 6 6-6',
		user: 'M12 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM6 21v-2a4 4 0 0 1 4-4h4a4 4 0 0 1 4 4v2',
		plug: 'M9 7V3M15 7V3M7 7h10v4a5 5 0 0 1-10 0zM12 16v5',
		logs: 'M14 3v4a1 1 0 0 0 1 1h4M17 21H7a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h7l5 5v11a2 2 0 0 1-2 2zM9 13h6M9 17h6',
		dots: 'M5 12h.01M12 12h.01M19 12h.01',
		key: 'M15.5 8.5a1 1 0 1 0 0-2 1 1 0 0 0 0 2zM20 4l-6.3 6.3a5 5 0 1 1-2-2L18 2h4v4h-2v2h-2',
		palette: 'M12 21a9 9 0 0 1 0-18c4.97 0 9 3.58 9 8a5 5 0 0 1-5 5h-1.5a1.5 1.5 0 0 0-1 2.6A1.5 1.5 0 0 1 12 21zM7.5 10.5h.01M12 7.5h.01M16.5 10.5h.01',
		forceoff: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM9 9h6v6H9z',
		reboot: 'M19.95 11a8 8 0 1 0-.5 4m.5 5v-5h-5',
		suspend: 'M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM10 9v6M14 9v6',
		external: 'M12 6H6a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-6M11 13l9-9M15 4h5v5',
		disk: 'M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3zM4 6v6c0 1.7 3.6 3 8 3s8-1.3 8-3V6M4 12v6c0 1.7 3.6 3 8 3s8-1.3 8-3v-6',
		folder: 'M5 4h4l3 3h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2',
		usb: 'M12 21a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM12 17V4M7 12v2l5 3M17 10v3l-5 3M10 6l2-2 2 2M16 8h2v2h-2zM7 9a1 1 0 1 0 0 2 1 1 0 0 0 0-2',
		camera: 'M5 7h1a2 2 0 0 0 2-2 1 1 0 0 1 1-1h6a1 1 0 0 1 1 1 2 2 0 0 0 2 2h1a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2M12 16a3 3 0 1 0 0-6 3 3 0 0 0 0 6z',
		edit: 'M7 7H6a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h9a2 2 0 0 0 2-2v-1M20.4 6.6a2.1 2.1 0 0 0-3-3L9 12v3h3zM16 5l3 3',
		code: 'M7 8l-4 4 4 4M17 8l4 4-4 4M14 4l-4 16',
		monitor: 'M3 5h18v12H3zM7 21h10M9 17v4M15 17v4',
		shield: 'M12 3a12 12 0 0 0 8.5 3A12 12 0 0 1 12 21 12 12 0 0 1 3.5 6 12 12 0 0 0 12 3',
		database: 'M4 6c0-1.7 3.6-3 8-3s8 1.3 8 3-3.6 3-8 3-8-1.3-8-3zM4 6v12c0 1.7 3.6 3 8 3s8-1.3 8-3V6',
		eject: 'M5 15h14L12 5zM5 19h14',
		link: 'M9 15l6-6M11 6l.5-.5a5 5 0 0 1 7 7l-.5.5M13 18l-.4.5a5 5 0 0 1-7-7L6 11',
		copy: 'M8 8h12v12H8zM16 8V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2h2',
		chip: 'M6 6h12v12H6zM9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4',
		keyboard: 'M2 6h20v12H2zM6 10h.01M10 10h.01M14 10h.01M18 10h.01M6 14h.01M18 14h.01M10 14h4',
		maximize: 'M4 8V4h4M16 4h4v4M20 16v4h-4M8 20H4v-4',
		save: 'M6 4h10l4 4v10a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2M12 17a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM14 4v4H8V4',
		undo: 'M9 14l-4-4 4-4M5 10h11a4 4 0 1 1 0 8h-1'
	};
</script>

<script lang="ts">
	let {
		name,
		size = 18,
		class: cls = '',
		label
	}: { name: string; size?: number; class?: string; label?: string } = $props();
</script>

<svg
	class="icon {cls}"
	width={size}
	height={size}
	viewBox="0 0 24 24"
	fill="none"
	stroke="currentColor"
	stroke-width="2"
	stroke-linecap="round"
	stroke-linejoin="round"
	role={label ? 'img' : undefined}
	aria-label={label}
	aria-hidden={label ? undefined : 'true'}
>
	<path d={icons[name] ?? icons.dots} />
</svg>

<style>
	.icon {
		flex-shrink: 0;
		vertical-align: middle;
	}
</style>
