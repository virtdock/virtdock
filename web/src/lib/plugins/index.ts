import { registry, type UIPlugin } from './registry.svelte';
import { core } from './core';

/**
 * Plugins compiled into the UI. Add your own here, e.g.
 *   import { myPlugin } from './my-plugin';
 *   const plugins: UIPlugin[] = [core, myPlugin];
 */
const plugins: UIPlugin[] = [core];

let installed = false;
export function installPlugins() {
	if (installed) return;
	installed = true;
	for (const p of plugins) registry.use(p);
}

export { registry };
export type { UIPlugin };
