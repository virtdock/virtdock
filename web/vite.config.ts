import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vitest/config';

// During development the Go backend runs on :8080 (see `make dev`); Vite
// proxies the API, the SSE stream and terminal WebSockets to it.
const backend = process.env.VIRTDOCK_BACKEND ?? 'http://127.0.0.1:8080';

export default defineConfig({
	plugins: [
		sveltekit({
			compilerOptions: {
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			// Single page app: the Go binary embeds `build/` and serves
			// index.html for every client-side route.
			adapter: adapter({ fallback: 'index.html', precompress: false })
		})
	],
	test: {
		include: ['src/**/*.test.ts'],
		environment: 'node'
	},
	server: {
		proxy: {
			'/api': { target: backend, ws: true, changeOrigin: false }
		}
	}
});
