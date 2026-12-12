import { api, type Job, type LogEntry, type MetricPoint, type NodeSummary, type Notification } from '../api';
import { upsert as upsertNotification } from '../notifications';
import { toasts } from './toast.svelte';

/**
 * Live application state, fed by the backend's Server-Sent Events stream
 * (/api/events). Holds the node list, per-node metric history for charts,
 * the activity log and job status.
 */
class LiveState {
	nodes = $state<NodeSummary[]>([]);
	history = $state<Record<string, MetricPoint[]>>({});
	activity = $state<LogEntry[]>([]);
	jobs = $state<Job[]>([]);
	/** Problems that need someone to act (the bell), open first. */
	notifications = $state<Notification[]>([]);
	connected = $state(false);
	/** Bumped when a VM's configuration changes ("domain" events), keyed node/name. */
	domainRev = $state<Record<string, number>>({});
	/** Bumped when runtime plugins change (installed, updated, removed…). */
	pluginsRev = $state(0);
	/** Bumped when placement rules change. */
	placementRev = $state(0);
	historySize = 720;

	private es?: EventSource;
	private retry = 1000;

	byId(id: string): NodeSummary | undefined {
		return this.nodes.find((n) => n.id === id);
	}

	start() {
		if (this.es) return;
		api.info().then((i) => (this.historySize = i.historySize)).catch(() => {});
		api.jobs().then((j) => (this.jobs = j)).catch(() => {});
		this.loadNotifications();
		this.connect();
	}

	stop() {
		this.es?.close();
		this.es = undefined;
		this.connected = false;
	}

	private connect() {
		const es = new EventSource('/api/events');
		this.es = es;

		es.addEventListener('nodes', (e) => {
			const list: NodeSummary[] = JSON.parse(e.data);
			this.nodes = list;
			// After a reconnect, catch up on notifications raised meanwhile.
			if (!this.connected) this.loadNotifications();
			this.connected = true;
			this.retry = 1000;
			// (Re)load history for every node; the stream only carries the latest point.
			for (const n of list) this.loadHistory(n.id);
		});
		es.addEventListener('node', (e) => this.upsert(JSON.parse(e.data)));
		es.addEventListener('node.removed', (e) => {
			const { id } = JSON.parse(e.data);
			this.nodes = this.nodes.filter((n) => n.id !== id);
			delete this.history[id];
		});
		es.addEventListener('log', (e) => {
			this.activity = [JSON.parse(e.data), ...this.activity].slice(0, 200);
		});
		es.addEventListener('job', (e) => this.upsertJob(JSON.parse(e.data)));
		es.addEventListener('notification', (e) => (this.notifications = upsertNotification(this.notifications, JSON.parse(e.data))));
		es.addEventListener('plugins', () => this.pluginsRev++);
		es.addEventListener('placement', () => this.placementRev++);
		es.addEventListener('domain', (e) => {
			const { node, name } = JSON.parse(e.data);
			const k = `${node}/${name}`;
			this.domainRev[k] = (this.domainRev[k] ?? 0) + 1;
		});
		es.onerror = () => {
			this.connected = false;
			es.close();
			this.es = undefined;
			// Session may have expired: a 401 on any API call redirects to login.
			api.info().catch(() => {});
			setTimeout(() => this.connect(), this.retry);
			this.retry = Math.min(this.retry * 2, 30000);
		};
	}

	loadNotifications() {
		api.notifications().then((l) => (this.notifications = l)).catch(() => {});
	}

	async loadHistory(id: string) {
		try {
			this.history[id] = await api.metrics(id);
		} catch {
			/* node may be gone */
		}
	}

	private upsert(n: NodeSummary) {
		const i = this.nodes.findIndex((x) => x.id === n.id);
		if (i >= 0) this.nodes[i] = n;
		else {
			this.nodes.push(n);
			this.loadHistory(n.id);
		}
		const p = n.latest;
		if (p) {
			const h = (this.history[n.id] ??= []);
			if (!h.length || h[h.length - 1].t < p.t) {
				h.push(p);
				if (h.length > this.historySize) h.splice(0, h.length - this.historySize);
			}
		}
	}

	private upsertJob(j: Job) {
		const i = this.jobs.findIndex((x) => x.id === j.id);
		const prev = i >= 0 ? this.jobs[i] : undefined;
		if (i >= 0) this.jobs[i] = j;
		else this.jobs = [j, ...this.jobs];
		if (prev?.status === 'running' && j.status === 'done') toasts.push('success', j.title + ' completed');
		if (prev?.status === 'running' && j.kind.startsWith('plugin-')) this.pluginsRev++;
		if (prev?.status === 'running' && j.status === 'failed') toasts.push('error', `${j.title} failed: ${j.error}`, 12000);
	}
}

export const live = new LiveState();
