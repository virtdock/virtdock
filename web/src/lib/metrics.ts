import type { MetricPoint, NodeSummary } from './api';

/** Max nodes drawn in one chart: the categorical palette has 8 fixed slots. */
export const MAX_SERIES = 8;

/** Stable colour slot for a node: follows the node, not its rank. */
export function slotFor(nodes: NodeSummary[], id: string): number {
	return (nodes.findIndex((n) => n.id === id) % MAX_SERIES) + 1;
}

/**
 * Aggregates per-node histories into one series by time bucket.
 * `weight` lets CPU be averaged by core count; `sum` adds values.
 */
export function aggregate(
	history: Record<string, MetricPoint[]>,
	nodes: NodeSummary[],
	pick: (p: MetricPoint) => number,
	mode: 'avg' | 'sum' = 'avg',
	bucketMs = 5000
): { t: number; v: number }[] {
	const buckets = new Map<number, { s: number; w: number; n: number }>();
	for (const n of nodes) {
		const w = mode === 'avg' ? (n.info?.cpus ?? 1) : 1;
		for (const p of history[n.id] ?? []) {
			const k = Math.round(p.t / bucketMs) * bucketMs;
			const b = buckets.get(k) ?? { s: 0, w: 0, n: 0 };
			b.s += pick(p) * w;
			b.w += w;
			b.n++;
			buckets.set(k, b);
		}
	}
	// Skip buckets not every node has reported into yet (e.g. the newest
	// one); otherwise sums dip at the right edge.
	const full = Math.max(0, ...[...buckets.values()].map((b) => b.n));
	return [...buckets.entries()]
		.filter(([, b]) => b.n === full)
		.sort((a, b) => a[0] - b[0])
		.map(([t, b]) => ({ t, v: mode === 'avg' ? b.s / b.w : b.s }));
}
