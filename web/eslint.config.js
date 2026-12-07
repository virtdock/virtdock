// ESLint (flat config): JavaScript + TypeScript + Svelte recommended rules.
// Type checking is svelte-check's job (`npm run check`); this catches the rest.
import js from '@eslint/js';
import svelte from 'eslint-plugin-svelte';
import { defineConfig } from 'eslint/config';
import globals from 'globals';
import ts from 'typescript-eslint';

export default defineConfig(
	{ ignores: ['build/', '.svelte-kit/', 'node_modules/', 'static/'] },
	js.configs.recommended,
	ts.configs.recommended,
	svelte.configs.recommended,
	{
		languageOptions: { globals: { ...globals.browser, ...globals.node } }
	},
	{
		files: ['**/*.svelte', '**/*.svelte.ts', '**/*.svelte.js'],
		languageOptions: { parserOptions: { parser: ts.parser, extraFileExtensions: ['.svelte'] } }
	},
	{
		rules: {
			// The Go server always serves the UI at "/" (no SvelteKit base path),
			// so wrapping every link and goto() in resolve() would add noise only.
			'svelte/no-navigation-without-resolve': 'off',
			// `_`-prefixed names are intentionally unused (destructuring, callbacks).
			'@typescript-eslint/no-unused-vars': ['error', { argsIgnorePattern: '^_', varsIgnorePattern: '^_', caughtErrors: 'none' }]
		}
	}
);
