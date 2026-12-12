import { describe, expect, it } from 'vitest';
import type { NodeSetupToken } from './api.ts';
import { localOnly, setupCommand } from './nodesetup.ts';

const tok: NodeSetupToken = {
	token: 'abc123',
	expires: '',
	publicKey: '',
	baseURL: '',
	selfSigned: false
};

describe('setupCommand', () => {
	it('uses the browser address without a baseURL', () => {
		expect(setupCommand(tok, 'http://192.168.1.5:8080')).toBe(
			'curl -fsSL http://192.168.1.5:8080/api/node-setup/script | sudo sh -s -- --token abc123'
		);
	});
	it('prefers the configured baseURL', () => {
		expect(setupCommand({ ...tok, baseURL: 'https://virtdock.example.com/' }, 'http://localhost:5173')).toContain(
			' https://virtdock.example.com/api/node-setup/script '
		);
	});
	it('pins a self-signed certificate', () => {
		const c = setupCommand({ ...tok, selfSigned: true, pin: 'sha256//AbC+/=' }, 'https://hv:8080');
		expect(c).toBe("curl -fsSLk --pinnedpubkey 'sha256//AbC+/=' https://hv:8080/api/node-setup/script | sudo sh -s -- --token abc123");
	});
});

describe('localOnly', () => {
	it('spots addresses only this computer can use', () => {
		expect(localOnly('http://localhost:5173')).toBe(true);
		expect(localOnly('http://127.0.0.1:8080')).toBe(true);
		expect(localOnly('http://[::1]:8080')).toBe(true);
		expect(localOnly('http://192.168.1.5:8080')).toBe(false);
		expect(localOnly('https://virtdock.lan')).toBe(false);
	});
});
