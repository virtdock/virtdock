// Typed client for the virtdock Go API. Types mirror internal/* structs.

export type NodeStatus = 'connecting' | 'online' | 'error';

export interface HostInfo {
	hostname: string;
	model: string;
	hypervisor: string;
	hypervisorVersion: string;
	libvirtVersion: string;
	cpus: number;
	mhz: number;
	sockets: number;
	cores: number;
	threads: number;
	memoryBytes: number;
}

export interface MetricPoint {
	t: number;
	cpu: number;
	mem: number;
	memUsed: number;
	memTotal: number;
	load1: number;
	netRx: number;
	netTx: number;
	vms: number;
}

export interface NodeSummary {
	id: string;
	name: string;
	description?: string;
	uri: string;
	source: 'config' | 'user';
	labels?: Record<string, string>;
	endpoint: { kind: string; host?: string; port?: string; user?: string };
	status: NodeStatus;
	error?: string;
	since: string;
	info?: HostInfo;
	latest?: MetricPoint;
	uptime?: number;
	load: [number, number, number];
	domains: {
		total: number;
		running: number;
		/** Memory and vCPUs given to running (and paused) VMs, not what the guests use. */
		memAssigned: number;
		vcpusAssigned: number;
		/** Every defined VM at its maximum: what all of them would need if started. */
		memDefined: number;
		vcpusDefined: number;
	};
	capabilities: { exec: boolean; terminal: boolean; migrate: boolean };
}

export interface Domain {
	name: string;
	uuid: string;
	id: number;
	state: string;
	vcpus: number;
	memoryBytes: number;
	maxMemoryBytes: number;
	cpuPercent: number;
	persistent: boolean;
	autostart: boolean;
	/** Saved settings differ from the running VM; they apply after shutdown + start. */
	pendingRestart?: boolean;
}

export interface LogEntry {
	id?: number;
	time: string;
	level: 'debug' | 'info' | 'warn' | 'error';
	node?: string;
	source: string;
	message: string;
}

/** A host's hardware inventory (GET /api/nodes/{id}/hardware). */
export interface Hardware {
	system: { vendor?: string; product?: string; version?: string; family?: string };
	bios: { vendor?: string; version?: string; date?: string };
	board: { vendor?: string; product?: string; version?: string };
	cpus: { socket?: string; model?: string; vendor?: string; family?: string; maxMhz?: number }[];
	memory: { locator?: string; bank?: string; size: string; type?: string; formFactor?: string; speed?: string; manufacturer?: string; partNumber?: string }[];
	pci: { address: string; class: string; product?: string; vendor?: string; driver?: string }[];
	/** What couldn't be read, if anything. */
	notes: string[];
}

/** A clone's new volume for one disk of the source VM. */
export interface CloneDisk {
	target: string;
	pool: string;
	/** New volume name. */
	name: string;
	sizeBytes: number;
	format: string;
	/** Source disk path (or pool/volume). */
	source?: string;
}

export interface CloneRequest {
	name: string;
	title: string;
	/** Overrides per disk; disks left out get the source's pool and a suggested name. */
	disks: Pick<CloneDisk, 'target' | 'pool' | 'name'>[];
	keepHostdevs: boolean;
	start: boolean;
}

/** What a clone creates (POST …/clone?dryRun=true). */
export interface ClonePlan {
	disks: CloneDisk[];
	/** Passthrough devices of the source. */
	hostdevs: number;
	/** The source's title. */
	title: string;
}

/** How a VM's disks relate to a migration target (GET …/migrate-plan). */
export interface MigratePlan {
	/** The storage mode that fits: '' (shared), 'all' or 'inc'. */
	suggested: '' | 'all' | 'inc';
	disks: PlanDisk[];
	issues: { level: 'error' | 'warn'; msg: string }[];
}

export interface PlanDisk {
	target: string;
	device: string;
	path: string;
	readOnly: boolean;
	pool?: string;
	poolType?: string;
	shared: boolean;
	onTarget: boolean;
	/** Target pool a copy lands in (chosen, same directory, or most free space). */
	targetPool?: string;
	/** Where the disk is on the target when that isn't `path`. */
	targetPath?: string;
	/** The target's pool on the same shared storage, whatever it's called. */
	sharedOn?: string;
	/** Target pools the disk can be copied into. */
	choices?: PoolChoice[];
	backing?: string;
	backingOnTarget: boolean;
	capacity: number;
	allocation: number;
}

export interface PoolChoice {
	name: string;
	type: string;
	path: string;
	available: number;
	/** Room for what the disk uses now. */
	fits: boolean;
}

export interface MigrateBody {
	target?: string;
	destURI?: string;
	live: boolean;
	persistent: boolean;
	undefineSource: boolean;
	copyStorage?: '' | 'all' | 'inc';
	/** Target pool per disk, by target device. */
	diskPools?: Record<string, string>;
	deleteSourceDisks?: boolean;
}

/** A node's editable settings (Nodes → a node → Edit). */
export interface NodeSettings {
	name: string;
	uri: string;
	description?: string;
	identityFile?: string;
	migrationURI?: string;
	/** Unset: on. */
	autostartRetry?: boolean;
}

/** A one-time setup command for a new node (Nodes → Add node). */
export interface NodeSetupToken {
	token: string;
	expires: string;
	/** virtdock's own SSH key, which the command installs on the node. */
	publicKey: string;
	/** The configured baseURL, if any; else the browser's address is used. */
	baseURL: string;
	selfSigned: boolean;
	/** A self-signed certificate's key, for curl --pinnedpubkey. */
	pin?: string;
}

/** Something that went wrong and needs someone to act (the bell). */
export interface Notification {
	id: string;
	kind: string;
	severity: 'error' | 'warning';
	node?: string;
	subject: { type: 'vm' | 'pool' | 'network' | 'task' | 'node' | string; name: string };
	title: string;
	message?: string;
	firstSeen: string;
	lastSeen: string;
	count: number;
	state: 'open' | 'dismissed';
	dismissedBy?: string;
	dismissedAt?: string;
}

export interface Job {
	id: string;
	kind: string;
	title: string;
	status: 'running' | 'done' | 'failed';
	error?: string;
	started: string;
	finished?: string;
	user?: string;
	node?: string;
	/** Progress in bytes; total 0 = unknown size. */
	done?: number;
	total?: number;
	/** Job-specific outcome, e.g. the path of a downloaded volume. */
	result?: string;
	/** The VM a job is about, and the node a migration goes to. */
	domain?: string;
	target?: string;
	/** What a running job does now ("disks", "memory", "finishing"…), in words in detail.
	 * A failed job keeps them, to show where it stopped. */
	phase?: string;
	detail?: string;
}

/** A volume created by an upload or download. */
export interface Imported {
	pool: string;
	name: string;
	path: string;
	format: 'raw' | 'qcow2';
	iso: boolean;
	bytes: number;
}

/** Upload a file into a storage pool; reports progress (0..1). Abort with signal. */
export function uploadImage(nodeId: string, pool: string, file: File, onProgress: (f: number) => void, signal?: AbortSignal): Promise<Imported> {
	return new Promise((resolve, reject) => {
		const xhr = new XMLHttpRequest();
		xhr.open('POST', `/api/nodes/${enc(nodeId)}/pools/${enc(pool)}/upload?name=${enc(file.name)}`);
		xhr.setRequestHeader('X-Requested-With', 'virtdock');
		xhr.setRequestHeader('Content-Type', 'application/octet-stream');
		xhr.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
		xhr.onload = () => {
			let body: { error?: string } & Partial<Imported> = {};
			try {
				body = JSON.parse(xhr.responseText);
			} catch {
				/* not json */
			}
			if (xhr.status === 401) onUnauthorized();
			if (xhr.status >= 200 && xhr.status < 300) resolve(body as Imported);
			else reject(new ApiError(xhr.status, body.error ?? xhr.statusText));
		};
		xhr.onerror = () => reject(new Error('Upload failed (connection lost)'));
		xhr.onabort = () => reject(new DOMException('Upload cancelled', 'AbortError'));
		signal?.addEventListener('abort', () => xhr.abort());
		xhr.send(file);
	});
}

/** What a user may do; each role includes the ones before it. */
export type Role = 'pending' | 'viewer' | 'operator' | 'admin';
export const ROLES: Role[] = ['pending', 'viewer', 'operator', 'admin'];

export interface User {
	id: string;
	login: string;
	name: string;
	email?: string;
	avatar?: string;
	provider: string;
	groups?: string[];
	role: Role;
	/** The role comes from adminUsers / adminGroups in the config. */
	configAdmin?: boolean;
	created?: string;
	lastLogin?: string;
}

export interface AuthConfig {
	local: 'none' | 'pam' | 'disabled';
	providers: { id: string; name: string; type: string }[];
	/** No admin yet: a signed-in user can claim it with the setup token. */
	setup: boolean;
}

export interface ProviderDetail {
	id: string;
	name: string;
	type: string;
	issuer?: string;
	callbackURL: string;
	allowAll?: boolean;
	allowedUsers?: string[];
	allowedDomains?: string[];
	allowedGroups?: string[];
	adminUsers?: string[];
	adminGroups?: string[];
	defaultRole: Role;
}

export interface SignInSetup {
	baseURL: string;
	baseURLFromConf: boolean;
	providers: ProviderDetail[];
	local: {
		mode: AuthConfig['local'];
		allowedUsers?: string[];
		allowedGroups?: string[];
		adminUsers?: string[];
		adminGroups?: string[];
		defaultRole: Role;
	};
}

export interface PluginManifest {
	id: string;
	name: string;
	version: string;
	description?: string;
	nav?: { label: string; path: string; icon?: string }[];
	/** Installed at runtime (rather than compiled in). */
	runtime?: boolean;
	state?: PluginState;
	ui?: PluginUI;
	/** URL prefix of the plugin's UI files. */
	assets?: string;
}

/** What a runtime plugin adds to the UI (plugin.json "ui"). */
export interface PluginUI {
	module: string;
	styles?: string[];
	nav?: { id: string; label: string; path: string; icon?: string; order?: number; role?: Role }[];
	pages?: { path: string; title: string; role?: Role }[];
	nodeTabs?: { id: string; label: string; icon?: string; order?: number; role?: Role }[];
	widgets?: { id: string; size?: string; order?: number; role?: Role }[];
}

export type PluginState = 'running' | 'starting' | 'crashed' | 'stopped' | 'disabled' | 'ready' | 'failed';

export interface PluginRelease {
	version: string;
	published?: string;
	notes?: string;
	url?: string;
}

/** A runtime plugin, as admins manage it. */
export interface PluginStatus {
	id: string;
	name: string;
	version: string;
	description?: string;
	homepage?: string;
	source: string;
	dev?: boolean;
	enabled: boolean;
	installedAt?: string;
	state: PluginState;
	detail?: string;
	busy?: 'installing' | 'updating' | 'removing';
	latest?: PluginRelease;
	updateAvailable?: boolean;
	latestError?: string;
	hasBackend: boolean;
	hasUI: boolean;
}

export interface PluginCatalogItem {
	source: string;
	name: string;
	description: string;
	official: boolean;
	allowed: boolean;
	installedId?: string;
	latest?: PluginRelease;
	error?: string;
}

export class ApiError extends Error {
	constructor(
		public status: number,
		message: string
	) {
		super(message);
	}
}

/** Called on any 401 so the app can send the user to the login page. */
let onUnauthorized: () => void = () => {};
export function setUnauthorizedHandler(fn: () => void) {
	onUnauthorized = fn;
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
	const headers: Record<string, string> = { 'X-Requested-With': 'virtdock' };
	if (body !== undefined) headers['Content-Type'] = 'application/json';
	const res = await fetch(path, {
		method,
		headers,
		body: body === undefined ? undefined : JSON.stringify(body),
		credentials: 'same-origin'
	});
	if (res.status === 401 && !path.startsWith('/api/auth/')) onUnauthorized();
	if (!res.ok) {
		let msg = res.statusText;
		try {
			msg = (await res.json()).error ?? msg;
		} catch {
			/* not json */
		}
		throw new ApiError(res.status, msg);
	}
	if (res.status === 204 || res.status === 202 && res.headers.get('content-length') === '0') {
		return undefined as T;
	}
	const text = await res.text();
	return (text ? JSON.parse(text) : undefined) as T;
}

export const api = {
	get: <T>(p: string) => request<T>('GET', p),
	post: <T>(p: string, body?: unknown) => request<T>('POST', p, body ?? {}),
	del: <T>(p: string) => request<T>('DELETE', p),
	put: <T>(p: string, body?: unknown) => request<T>('PUT', p, body ?? {}),
	patch: <T>(p: string, body?: unknown) => request<T>('PATCH', p, body ?? {}),

	nodes: () => request<NodeSummary[]>('GET', '/api/nodes'),
	node: (id: string) => request<NodeSummary>('GET', `/api/nodes/${enc(id)}`),
	metrics: (id: string, since = 0) => request<MetricPoint[]>('GET', `/api/nodes/${enc(id)}/metrics?since=${since}`),
	/** Averages over [from, to) from the metric history, at most ~points. */
	metricsRange: (id: string, from: number, to: number, points = 400) =>
		request<MetricPoint[]>('GET', `/api/nodes/${enc(id)}/metrics?from=${Math.floor(from)}&to=${Math.floor(to)}&points=${points}`),
	domains: (id: string) => request<Domain[]>('GET', `/api/nodes/${enc(id)}/domains`),
	domainAction: (id: string, dom: string, action: string) =>
		request<void>('POST', `/api/nodes/${enc(id)}/domains/${enc(dom)}/${enc(action)}`, {}),
	migrate: (
		id: string,
		dom: string,
		body: MigrateBody
	) =>
		request<Job>('POST', `/api/nodes/${enc(id)}/domains/${enc(dom)}/migrate`, body),
	cpuModels: (id: string, arch = '', machine = '') =>
		request<CPUChoices>('GET', `/api/nodes/${enc(id)}/cpu-models?arch=${encodeURIComponent(arch)}&machine=${encodeURIComponent(machine)}`),
	placement: () => request<PlacementStatus[]>('GET', '/api/placement'),
	savePlacement: (r: Omit<PlacementRule, 'id'> & { id?: string }) =>
		r.id ? request<PlacementRule>('PUT', `/api/placement/${enc(r.id)}`, r) : request<PlacementRule>('POST', '/api/placement', r),
	deletePlacement: (id: string) => request<void>('DELETE', `/api/placement/${enc(id)}`),
	migrationTargets: (id: string) => request<NodeSummary[]>('GET', `/api/nodes/${enc(id)}/migration-targets`),
	hardware: (id: string) => request<Hardware>('GET', `/api/nodes/${enc(id)}/hardware`),
	clonePlan: (id: string, dom: string, body: CloneRequest) =>
		request<ClonePlan>('POST', `/api/nodes/${enc(id)}/domains/${enc(dom)}/clone?dryRun=true`, body),
	clone: (id: string, dom: string, body: CloneRequest) =>
		request<{ name: string; warnings?: string[] }>('POST', `/api/nodes/${enc(id)}/domains/${enc(dom)}/clone`, body),
	migratePlan: (id: string, dom: string, target: string, pools: Record<string, string> = {}) => {
		const p = Object.entries(pools)
			.filter(([, v]) => v)
			.map(([k, v]) => `${k}:${v}`)
			.join(',');
		return request<MigratePlan>('GET', `/api/nodes/${enc(id)}/domains/${enc(dom)}/migrate-plan?target=${enc(target)}${p ? `&pools=${encodeURIComponent(p)}` : ''}`);
	},
	nodeLogs: (id: string, q: { lines?: number; priority?: number; unit?: string }) =>
		request<LogEntry[]>('GET', `/api/nodes/${enc(id)}/logs?${qs(q)}`),
	power: (id: string, action: 'reboot' | 'poweroff') => request<void>('POST', `/api/nodes/${enc(id)}/power`, { action }),
	reconnect: (id: string) => request<void>('POST', `/api/nodes/${enc(id)}/reconnect`, {}),
	nodeConfig: (id: string) => request<NodeSettings>('GET', `/api/nodes/${enc(id)}/config`),
	updateNode: (id: string, n: NodeSettings) => request<NodeSummary>('PATCH', `/api/nodes/${enc(id)}`, n),
	addNode: (n: { name: string; uri: string; description?: string; identityFile?: string; migrationURI?: string; autostartRetry?: boolean }) =>
		request<NodeSummary>('POST', '/api/nodes', n),
	nodeSetupToken: () => request<NodeSetupToken>('POST', '/api/node-setup/tokens', {}),
	sshKey: () => request<{ publicKey: string }>('GET', '/api/ssh-key'),
	removeNode: (id: string) => request<void>('DELETE', `/api/nodes/${enc(id)}`),
	logs: (limit = 50) => request<LogEntry[]>('GET', `/api/logs?limit=${limit}`),
	jobs: () => request<Job[]>('GET', '/api/jobs'),
	notifications: () => request<Notification[]>('GET', '/api/notifications'),
	dismissNotification: (id: string) => request<Notification>('POST', `/api/notifications/${enc(id)}/dismiss`, {}),
	dismissAllNotifications: () => request<{ dismissed: number }>('POST', '/api/notifications/dismiss-all', {}),
	cancelJob: (job: string) => request<void>('POST', `/api/jobs/${enc(job)}/cancel`, {}),
	plugins: () => request<PluginManifest[]>('GET', '/api/plugins'),
	installedPlugins: () => request<PluginStatus[]>('GET', '/api/plugins/installed'),
	pluginCatalog: () => request<PluginCatalogItem[]>('GET', '/api/plugins/catalog'),
	checkPluginUpdates: () => request<PluginStatus[]>('POST', '/api/plugins/check', {}),
	installPlugin: (source: string) => request<Job>('POST', '/api/plugins/install', { source }),
	updatePlugins: (ids: string[]) => request<Job[]>('POST', '/api/plugins/update', { ids }),
	removePlugins: (ids: string[]) => request<void>('POST', '/api/plugins/remove', { ids }),
	enablePlugins: (ids: string[], enabled: boolean) => request<void>('POST', '/api/plugins/enable', { ids, enabled }),
	restartPlugin: (id: string) => request<void>('POST', `/api/plugins/installed/${enc(id)}/restart`, {}),
	pluginLogs: (id: string) => request<string[]>('GET', `/api/plugins/installed/${enc(id)}/logs`),
	info: () => request<{ version: string; pollInterval: number; historySize: number }>('GET', '/api/info'),

	authConfig: () => request<AuthConfig>('GET', '/api/auth/config'),
	me: () => request<User | null>('GET', '/api/auth/me'),
	login: (username: string, password: string) => request<User>('POST', '/api/auth/login', { username, password }),
	logout: () => request<void>('POST', '/api/auth/logout', {}),
	claimAdmin: (token: string) => request<User>('POST', '/api/auth/claim', { token }),
	signInSetup: () => request<SignInSetup>('GET', '/api/auth/providers'),
	users: () => request<User[]>('GET', '/api/users'),
	setRole: (id: string, role: Role) => request<User>('PATCH', `/api/users/${enc(id)}`, { role }),
	signOutUser: (id: string) => request<void>('POST', `/api/users/${enc(id)}/signout`, {}),
	removeUser: (id: string) => request<void>('DELETE', `/api/users/${enc(id)}`)
};

function enc(s: string) {
	return encodeURIComponent(s);
}

function qs(q: Record<string, string | number | undefined>) {
	const p = new URLSearchParams();
	for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== '') p.set(k, String(v));
	return p.toString();
}

// ---- VM detail / configuration (internal/virt) ----

export interface VMDisk {
	target: string;
	bus: string;
	device: 'disk' | 'cdrom' | 'floppy' | 'lun';
	type: string;
	source: string;
	pool?: string;
	volume?: string;
	format?: string;
	readonly: boolean;
	shareable: boolean;
	bootOrder?: number;
	cache?: string;
	capacity?: number;
	allocation?: number;
}
export interface VMInterface {
	mac: string;
	type: string;
	source: string;
	mode?: string;
	model?: string;
	linkState: string;
	bootOrder?: number;
	target?: string;
	ips: string[];
}
export interface VMFilesystem {
	source: string;
	target: string;
	driver: string;
	readonly: boolean;
}
export interface VMHostdev {
	type: string;
	id: string;
	address?: string;
	vendor?: string;
	product?: string;
}
export interface VMGraphics {
	type: 'vnc' | 'spice';
	port: number;
	listen: string;
	autoport: boolean;
	password: boolean;
}
export interface VMConfig {
	name: string;
	uuid: string;
	id?: number;
	title?: string;
	description?: string;
	state: string;
	persistent: boolean;
	autostart: boolean;
	osinfo?: string;
	/** OS name picked in virtdock's create wizard, if it made the VM. */
	osName?: string;
	type: string;
	arch: string;
	machine: string;
	firmware: string;
	secureBoot: boolean;
	bootOrder: string[];
	vcpus: number;
	maxVcpus: number;
	cpuMode: string;
	/** The named model, for cpuMode custom. */
	cpuModel?: string;
	memoryBytes: number;
	maxMemoryBytes: number;
	sharedMemory: boolean;
	disks: VMDisk[];
	interfaces: VMInterface[];
	filesystems: VMFilesystem[];
	hostdevs: VMHostdev[];
	graphics: VMGraphics[];
	video?: string;
	serial: boolean;
	tpm?: string;
	guestAgent: boolean;
	agentOnline: boolean;
	pendingRestart: boolean;
}
export interface VMDetail extends VMConfig {
	next?: VMConfig;
	/** What the next shutdown + start changes, in words. */
	pendingChanges?: string[];
	cpuPercent: number;
	snapshots: number;
	node: string;
}
export interface VMPoint {
	t: number;
	cpu: number;
	memUsed: number;
	memTotal: number;
	diskRd: number;
	diskWr: number;
	netRx: number;
	netTx: number;
}
export interface Snapshot {
	name: string;
	description?: string;
	state: string;
	created: string;
	parent?: string;
	current: boolean;
	memory: boolean;
	external: boolean;
}
export interface DiskSpec {
	/** copy: a new volume copied from `source` (a cloud image), grown to sizeBytes. */
	mode: 'new' | 'copy' | 'existing' | 'cdrom';
	source?: string;
	/** Make this the first boot device (per-device boot order). */
	bootFirst?: boolean;
	/** USB disks: present as a removable stick. */
	removable?: boolean;
	pool?: string;
	name?: string;
	sizeBytes?: number;
	format?: string;
	path?: string;
	bus?: string;
	cache?: string;
	readonly?: boolean;
}
export interface NICSpec {
	type: 'network' | 'bridge' | 'direct';
	source: string;
	mode?: string;
	model?: string;
	mac?: string;
}
export interface FilesystemSpec {
	source: string;
	target: string;
	driver: 'virtiofs' | '9p';
	readonly: boolean;
}
export interface Settings {
	title?: string;
	description?: string;
	vcpus?: number;
	maxVcpus?: number;
	cpuMode?: string;
	cpuModel?: string;
	memoryBytes?: number;
	maxMemoryBytes?: number;
	bootOrder?: string[];
	autostart?: boolean;
	machine?: string;
}
export interface MachineChoices {
	current: string;
	/** Newest first; only the VM's own family (pc-q35-*, pc-i440fx-* ...). */
	choices: { name: string; nodes: string[]; all: boolean }[];
	/** The newest machine type every online node offers. */
	recommended?: string;
	/** Online nodes whose machine types could not be read. */
	unknown?: string[];
}
export interface CPUChoices {
	/** Each node's CPU, as the named model closest to it. */
	hosts: { node: string; model: string; vendor?: string }[];
	/** Named models this node can run, newest first, with the nodes that can too. */
	choices: { name: string; nodes: string[]; all: boolean }[];
	/** The newest model every online node can run. */
	recommended?: string;
	unknown?: string[];
}
export interface PlacementRule {
	id: string;
	name: string;
	vms: string[];
	/** Required: migrations that break it are refused. Otherwise preferred (a warning). */
	strict: boolean;
}
export interface PlacementStatus extends PlacementRule {
	/** Where each VM is: the node running it, or holding it when shut off. */
	where: { vm: string; node?: string; running: boolean }[];
	/** Node IDs that have more than one of the rule's VMs. */
	broken: string[];
}
export interface HostDevice {
	id: string;
	type: 'pci' | 'usb';
	address: string;
	vendor: string;
	product: string;
	vendorId: string;
	productId: string;
	class?: string;
	iommuGroup: number;
	driver?: string;
	usedBy?: string;
}

// ---- host objects ----

export interface Network {
	name: string;
	uuid: string;
	mode: string;
	bridge: string;
	forwardDev?: string;
	ipv4?: string;
	ipv6?: string;
	dhcpStart?: string;
	dhcpEnd?: string;
	domain?: string;
	active: boolean;
	autostart: boolean;
	persistent: boolean;
	xml?: string;
}
export interface NetworkSpec {
	name: string;
	mode: string;
	bridge?: string;
	forwardDev?: string;
	ipv4?: string;
	dhcp: boolean;
	dhcpStart?: string;
	dhcpEnd?: string;
	domain?: string;
	autostart: boolean;
}
export interface Lease {
	mac: string;
	ip: string;
	prefix: number;
	hostname?: string;
	expiry: number;
}
export interface Pool {
	name: string;
	uuid: string;
	type: string;
	path: string;
	source?: string;
	active: boolean;
	autostart: boolean;
	persistent: boolean;
	capacity: number;
	allocation: number;
	available: number;
	xml?: string;
}
export interface PoolSpec {
	name: string;
	type: string;
	path?: string;
	host?: string;
	sourcePath?: string;
	format?: string;
	nfsVersion?: string;
	devices?: string[];
	vgName?: string;
	build: boolean;
	autostart: boolean;
}
export interface Volume {
	name: string;
	path: string;
	type: string;
	format: string;
	capacity: number;
	allocation: number;
	usedBy: string[];
}
export interface HostInterface {
	name: string;
	kind: string;
	state: string;
	mac?: string;
	mtu: number;
	master?: string;
	addrs: string[];
}
export interface FirewallZone {
	name: string;
	active: boolean;
	default: boolean;
	target: string;
	interfaces: string[];
	sources: string[];
	services: string[];
	ports: string[];
	masquerade: boolean;
	forward: boolean;
	richRules: string[];
}
export interface Firewall {
	backend: string;
	running: boolean;
	writable: boolean;
	message?: string;
	zones: FirewallZone[];
	services: string[];
}
export interface HostCaps {
	arch: string;
	domainType: string;
	emulator: string;
	machines: string[];
	defaultMachine: string;
	maxVcpus: number;
	firmwares: string[];
	secureBoot: boolean;
	tpm: boolean;
	virtiofs: boolean;
	videos: string[] | null;
	graphics: string[] | null;
}
export interface CreateOptions {
	caps: HostCaps;
	networks: Network[];
	pools: Pool[];
	bridges: string[];
	interfaces: string[];
	existing: string[] | null;
}
export interface CreateRequest {
	name: string;
	title?: string;
	description?: string;
	osinfo?: string;
	osName?: string;
	osFamily: string;
	machine?: string;
	firmware: string;
	secureBoot: boolean;
	tpm: boolean;
	vcpus: number;
	cpuMode?: string;
	cpuModel?: string;
	memoryBytes: number;
	install: 'iso' | 'pxe' | 'import' | 'none';
	iso?: string;
	disks: DiskSpec[];
	nics: NICSpec[];
	filesystems?: FilesystemSpec[];
	graphics: 'vnc' | 'spice' | 'none';
	video?: string;
	guestAgent: boolean;
	rng: boolean;
	serial: boolean;
	autostart: boolean;
	start: boolean;
	cloudInit?: CloudInitSpec;
}

/** First-boot setup: simple settings, or the user-data and network-config files. */
export interface CloudInitSpec {
	mode: 'simple' | 'custom';
	simple?: CloudInitSimple;
	userData?: string;
	networkConfig?: string;
	pool?: string;
}
export interface CloudInitSimple {
	hostname?: string;
	user: string;
	shell?: string;
	sshKeys?: string[];
	password?: string;
	sshPassword?: boolean;
	timezone?: string;
	packages?: string[];
	upgrade?: boolean;
	guestAgent?: boolean;
	commands?: string[];
	network?: { address: string; gateway?: string; dns?: string[] } | null;
}
export interface CloudInitIssue {
	severity: 'error' | 'warning' | 'info';
	line?: number;
	column?: number;
	path?: string;
	message: string;
}
export interface CloudInitResult {
	kind: 'empty' | 'cloud-config' | 'script' | 'talos' | 'other' | 'network-v1' | 'network-v2' | 'unknown';
	valid: boolean;
	issues: CloudInitIssue[];
}

export const cloudInitApi = {
	validate: (userData: string, networkConfig: string) =>
		request<{ userData: CloudInitResult; networkConfig: CloudInitResult; schemaVersion: string }>('POST', '/api/cloud-init/validate', { userData, networkConfig }),
	render: (simple: CloudInitSimple) =>
		request<{ userData: string; networkConfig: string; fields: { field: string; message: string }[] }>('POST', '/api/cloud-init/render', simple)
};

type Pending = { pendingRestart: boolean };

const vmPath = (id: string, vm: string) => `/api/nodes/${enc(id)}/domains/${enc(vm)}`;
const nodePath = (id: string) => `/api/nodes/${enc(id)}`;

export const vmApi = {
	detail: (id: string, vm: string) => request<VMDetail>('GET', vmPath(id, vm)),
	xml: async (id: string, vm: string, inactive = false) => {
		const res = await fetch(`${vmPath(id, vm)}/xml${inactive ? '?inactive=1' : ''}`, { credentials: 'same-origin' });
		if (!res.ok) throw new ApiError(res.status, (await res.json().catch(() => ({}))).error ?? res.statusText);
		return res.text();
	},
	defineXML: (id: string, vm: string, xml: string) => request<Pending>('PUT', `${vmPath(id, vm)}/xml`, { xml }),
	settings: (id: string, vm: string, s: Settings) => request<Pending>('PATCH', vmPath(id, vm), s),
	machines: (id: string, vm: string) => request<MachineChoices>('GET', `${vmPath(id, vm)}/machines`),
	remove: (id: string, vm: string, storage: boolean) =>
		request<{ warnings?: string[] } | undefined>('DELETE', `${vmPath(id, vm)}?storage=${storage}`),
	metrics: (id: string, vm: string, since = 0) => request<VMPoint[]>('GET', `${vmPath(id, vm)}/metrics?since=${since}`),
	metricsRange: (id: string, vm: string, from: number, to: number, points = 400) =>
		request<VMPoint[]>('GET', `${vmPath(id, vm)}/metrics?from=${Math.floor(from)}&to=${Math.floor(to)}&points=${points}`),
	addDisk: (id: string, vm: string, s: DiskSpec) => request<Pending>('POST', `${vmPath(id, vm)}/disks`, s),
	removeDisk: (id: string, vm: string, target: string, storage: boolean) =>
		request<Pending>('DELETE', `${vmPath(id, vm)}/disks/${enc(target)}?storage=${storage}`),
	media: (id: string, vm: string, target: string, path: string, bootFirst = false) =>
		request<Pending>('PUT', `${vmPath(id, vm)}/disks/${enc(target)}/media`, { path, bootFirst }),
	addNIC: (id: string, vm: string, s: NICSpec) => request<Pending>('POST', `${vmPath(id, vm)}/interfaces`, s),
	removeNIC: (id: string, vm: string, mac: string) => request<Pending>('DELETE', `${vmPath(id, vm)}/interfaces/${enc(mac)}`),
	link: (id: string, vm: string, mac: string, up: boolean) =>
		request<Pending>('PUT', `${vmPath(id, vm)}/interfaces/${enc(mac)}/link`, { up }),
	addFS: (id: string, vm: string, s: FilesystemSpec) => request<Pending>('POST', `${vmPath(id, vm)}/filesystems`, s),
	removeFS: (id: string, vm: string, tag: string) => request<Pending>('DELETE', `${vmPath(id, vm)}/filesystems/${enc(tag)}`),
	addHostdev: (id: string, vm: string, devId: string) => request<Pending>('POST', `${vmPath(id, vm)}/hostdevs`, { id: devId }),
	removeHostdev: (id: string, vm: string, devId: string) => request<Pending>('DELETE', `${vmPath(id, vm)}/hostdevs/${enc(devId)}`),
	snapshots: (id: string, vm: string) => request<Snapshot[]>('GET', `${vmPath(id, vm)}/snapshots`),
	snapshot: (id: string, vm: string, s: { name?: string; description?: string; diskOnly?: boolean }) =>
		request<void>('POST', `${vmPath(id, vm)}/snapshots`, s),
	revert: (id: string, vm: string, snap: string) => request<void>('POST', `${vmPath(id, vm)}/snapshots/${enc(snap)}/revert`, {}),
	deleteSnapshot: (id: string, vm: string, snap: string) => request<void>('DELETE', `${vmPath(id, vm)}/snapshots/${enc(snap)}`),
	wsURL: (id: string, vm: string, kind: 'vnc' | 'serial') =>
		`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}${vmPath(id, vm)}/${kind}`
};

export const hostApi = {
	createOptions: (id: string) => request<CreateOptions>('GET', `${nodePath(id)}/create-options`),
	create: (id: string, r: CreateRequest, dryRun = false) =>
		request<{ name?: string; warnings?: string[] | null; xml?: string; volumes?: { pool: string; name: string }[] }>(
			'POST',
			`${nodePath(id)}/domains${dryRun ? '?dryRun=true' : ''}`,
			r
		),
	networks: (id: string) => request<Network[]>('GET', `${nodePath(id)}/networks`),
	createNetwork: (id: string, s: NetworkSpec) => request<{ warnings?: string[] }>('POST', `${nodePath(id)}/networks`, s),
	networkAction: (id: string, net: string, action: string) => request<void>('POST', `${nodePath(id)}/networks/${enc(net)}/${action}`, {}),
	leases: (id: string, net: string) => request<Lease[]>('GET', `${nodePath(id)}/networks/${enc(net)}/leases`),
	pools: (id: string) => request<Pool[]>('GET', `${nodePath(id)}/pools`),
	createPool: (id: string, s: PoolSpec) => request<void>('POST', `${nodePath(id)}/pools`, s),
	poolAction: (id: string, pool: string, action: string) => request<void>('POST', `${nodePath(id)}/pools/${enc(pool)}/${action}`, {}),
	volumes: (id: string, pool: string) => request<Volume[]>('GET', `${nodePath(id)}/pools/${enc(pool)}/volumes`),
	createVolume: (id: string, pool: string, v: { name: string; sizeBytes: number; format: string }) =>
		request<{ path: string }>('POST', `${nodePath(id)}/pools/${enc(pool)}/volumes`, v),
	importCheck: (id: string, pool: string, name: string) =>
		request<{ name: string }>('GET', `${nodePath(id)}/pools/${enc(pool)}/import-check?name=${enc(name)}`),
	download: (id: string, pool: string, url: string, name?: string) =>
		request<Job>('POST', `${nodePath(id)}/pools/${enc(pool)}/download`, { url, name: name || undefined }),
	deleteVolume: (id: string, pool: string, vol: string) => request<void>('DELETE', `${nodePath(id)}/pools/${enc(pool)}/volumes/${enc(vol)}`),
	devices: (id: string) => request<HostDevice[]>('GET', `${nodePath(id)}/devices`),
	interfaces: (id: string) => request<HostInterface[]>('GET', `${nodePath(id)}/interfaces`),
	firewall: (id: string) => request<Firewall>('GET', `${nodePath(id)}/firewall`),
	firewallChange: (id: string, c: { zone: string; op: 'add' | 'remove'; kind: 'service' | 'port'; value: string }) =>
		request<void>('POST', `${nodePath(id)}/firewall`, c)
};
