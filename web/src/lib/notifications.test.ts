import { describe, expect, it } from 'vitest';
import type { Notification } from './api';
import { bellLevel, openCount, subjectHref, upsert } from './notifications';

function note(p: Partial<Notification>): Notification {
	return {
		id: 'a',
		kind: 'vm-crashed',
		severity: 'error',
		node: 'virt2',
		subject: { type: 'vm', name: 'web' },
		title: 'VM web crashed',
		firstSeen: '2026-12-12T10:00:00Z',
		lastSeen: '2026-12-12T10:00:00Z',
		count: 1,
		state: 'open',
		...p
	};
}

describe('bell', () => {
	it('counts open ones only', () => {
		expect(openCount([note({}), note({ id: 'b', state: 'dismissed' })])).toBe(1);
	});
	it('takes the worst open severity', () => {
		expect(bellLevel([])).toBe('none');
		expect(bellLevel([note({ state: 'dismissed' })])).toBe('none');
		expect(bellLevel([note({ severity: 'warning' })])).toBe('warning');
		expect(bellLevel([note({ severity: 'warning' }), note({ id: 'b' })])).toBe('error');
		expect(bellLevel([note({ severity: 'warning' }), note({ id: 'b', state: 'dismissed' })])).toBe('warning');
	});
});

describe('subjectHref', () => {
	it('links to the page of the subject', () => {
		expect(subjectHref(note({ subject: { type: 'vm', name: 'my vm' } }))).toBe('/nodes/virt2/vms/my%20vm');
		expect(subjectHref(note({ subject: { type: 'pool', name: 'nas' } }))).toBe('/nodes/virt2?tab=storage');
		expect(subjectHref(note({ subject: { type: 'task', name: 'j1' } }))).toBe('/tasks');
		expect(subjectHref(note({ subject: { type: 'node', name: 'virt2' } }))).toBe('/nodes/virt2');
		expect(subjectHref(note({ node: undefined }))).toBeNull();
		expect(subjectHref(note({ subject: { type: 'other', name: 'x' } }))).toBeNull();
	});
});

describe('upsert', () => {
	it('replaces by id and keeps open ones first, newest first', () => {
		const old = note({ id: 'old', lastSeen: '2026-12-12T09:00:00Z' });
		const gone = note({ id: 'gone', state: 'dismissed', lastSeen: '2026-12-12T11:00:00Z' });
		let l = upsert([old, gone], note({ id: 'new', lastSeen: '2026-12-12T10:00:00Z' }));
		expect(l.map((n) => n.id)).toEqual(['new', 'old', 'gone']);
		l = upsert(l, { ...gone, state: 'open', count: 2 });
		expect(l.map((n) => n.id)).toEqual(['gone', 'new', 'old']);
		expect(l[0].count).toBe(2);
		l = upsert(l, { ...l[0], state: 'dismissed' });
		expect(l.map((n) => n.id)).toEqual(['new', 'old', 'gone']);
	});
});
