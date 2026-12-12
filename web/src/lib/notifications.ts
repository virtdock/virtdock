import type { Notification } from './api';

/** Open notifications, the bell's count. */
export function openCount(list: Notification[]): number {
	return list.filter((n) => n.state === 'open').length;
}

/** The bell's colour: error if any open one is an error. */
export function bellLevel(list: Notification[]): 'none' | 'warning' | 'error' {
	const open = list.filter((n) => n.state === 'open');
	if (!open.length) return 'none';
	return open.some((n) => n.severity === 'error') ? 'error' : 'warning';
}

/** Where to look at what a notification is about, if virtdock has a page for it. */
export function subjectHref(n: Notification): string | null {
	const node = n.node ? encodeURIComponent(n.node) : '';
	switch (n.subject.type) {
		case 'vm':
			return node ? `/nodes/${node}/vms/${encodeURIComponent(n.subject.name)}` : null;
		case 'pool':
			return node ? `/nodes/${node}?tab=storage` : null;
		case 'network':
			return node ? `/nodes/${node}?tab=networking` : null;
		case 'task':
			return '/tasks';
		case 'node':
			return node ? `/nodes/${node}` : null;
	}
	return null;
}

/** The link's label, e.g. "Open VM". */
export function subjectLabel(n: Notification): string {
	return { vm: 'Open VM', pool: 'Open storage', network: 'Open networks', task: 'Open tasks', node: 'Open node' }[n.subject.type] ?? 'Open';
}

/** Open first, then dismissed; each newest lastSeen first (as the server sorts). */
export function sortNotifications(list: Notification[]): Notification[] {
	return [...list].sort((a, b) => {
		if (a.state !== b.state) return a.state === 'open' ? -1 : 1;
		return Date.parse(b.lastSeen) - Date.parse(a.lastSeen);
	});
}

/** Replace n by id, or add it, keeping the order. */
export function upsert(list: Notification[], n: Notification): Notification[] {
	return sortNotifications([...list.filter((x) => x.id !== n.id), n]);
}
