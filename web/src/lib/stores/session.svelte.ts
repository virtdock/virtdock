import { api, ROLES, type AuthConfig, type Role, type User } from '../api';

class Session {
	user = $state<User | null>(null);
	config = $state<AuthConfig | null>(null);
	loaded = $state(false);

	async load() {
		try {
			this.config = await api.authConfig();
			this.user = await api.me();
		} catch {
			this.user = null;
		}
		this.loaded = true;
		return this.user;
	}

	/** Whether the signed-in user has at least role `min`. The server checks
	 * every request again; this only decides what the UI offers. */
	can(min: Role): boolean {
		const r = this.user?.role ?? 'pending';
		return ROLES.indexOf(r) >= ROLES.indexOf(min);
	}

	async logout() {
		await api.logout();
		this.user = null;
	}
}

export const session = new Session();
