# Plugins

Plugins add pages, node tabs and dashboard widgets to virtdock, with a
backend of their own. They are installed from GitHub releases while virtdock
runs; nothing has to be rebuilt.

- [Using plugins](#using-plugins): install, update, remove
- [Security](#security): what a plugin can do
- [Writing a plugin](#writing-a-plugin): package, backend, UI, releases

Official plugins:

| Plugin | What it does |
| --- | --- |
| [Updates & maintenance](https://github.com/virtdock/maintenance) | Pending OS updates per node; rolling maintenance that migrates VMs away, updates, reboots and brings them back |
| [Alerts](https://github.com/virtdock/alerts) | Notifications when nodes go down, memory, disks or storage pools fill up, VMs crash or tasks fail; ntfy, email, Slack, Discord, Telegram or webhook |

## Using plugins

Admins manage plugins under **Settings → Plugins**:

- **Add plugin** offers the official plugins and any from the config's
  `plugins.catalog`, or takes a GitHub repository (`owner/repo` or its URL).
  The official list is [plugins/catalog.json](../plugins/catalog.json),
  read from GitHub (at most once an hour), so new plugins appear without
  updating virtdock. Without internet access the list built into virtdock
  is used.
  virtdock downloads the latest release for its OS and CPU, checks it
  against the release's `checksums.txt`, and starts it.
- **Check for updates** asks GitHub for newer releases (virtdock also checks
  twice a day). Plugins with an update get a badge; **Update all** or
  **Update** on a row installs it.
- **Select several plugins** with the checkboxes to update, enable, disable
  or remove just those.
- **Logs** shows the plugin backend's recent output; **Restart** restarts it.
- **Remove** stops the plugin and deletes it, including its data.

The list of installed plugins is in the database. The packages are unpacked
in `<dataDir>/plugins/`, one directory per installed version, plus
`<id>/data` for files a plugin writes, which is kept across updates. A plugin's
data belongs in the storage API (below), which keeps it in the database. With
[several virtdock instances](cluster.md), plugins run on the leader, and a new
leader downloads the packages it is missing.

Config (`config.yaml`):

```yaml
plugins:
  # disabled: true              # don't install or run plugins at all
  allowedSources:               # where plugins may be installed from
    - github.com/virtdock/*     # the default
    # - github.com/me/my-plugin
  # catalogURL: none            # official plugin list (default: plugins/catalog.json
                                # in virtdock's GitHub repo; "none": built-in list only)
  catalog:                      # extra suggestions in "Add plugin"
    - source: github.com/me/my-plugin
      name: My plugin
      description: Does a thing
  githubToken: ${GITHUB_TOKEN}  # optional: higher API rate limit, private repos
  dev:                          # load plugins from local directories (development)
    - ~/src/my-plugin
```

## Security

**A plugin is code you run with admin rights.** Install only plugins you
trust, and only from repositories you allow in `plugins.allowedSources`.

What virtdock does to limit the damage:

- **Sources:** only repositories matching `allowedSources` can be installed
  (default: the `virtdock` GitHub organisation).
- **Integrity:** the package must match the SHA-256 in the release's
  `checksums.txt`. Archives with links, absolute paths, `..` or excessive
  size are refused.
- **Separate process:** the backend runs as its own program, listening on a
  random port on 127.0.0.1. It gets a minimal environment, not virtdock's.
  It does run as the same OS user as virtdock, so it is not a sandbox.
- **No user credentials:** requests from the browser reach the plugin
  through virtdock, which removes cookies and `Authorization` headers and
  passes only the signed-in user's id, name and role. The plugin can't act
  as that user.
- **Its own API token:** the plugin calls virtdock's API with a token that
  is valid only while the plugin runs. Its actions show up in the activity
  log under the plugin's name. The token has the admin role.
- **UI:** the plugin's UI module runs in virtdock's page, like virtdock's own
  code. It can do whatever the signed-in user can in the browser.

## Writing a plugin

A plugin is a GitHub repository whose releases contain one `.tar.gz` per
platform. The [maintenance plugin](https://github.com/virtdock/maintenance)
is a complete example (Go backend, Svelte UI, release workflow).

### Package

```
plugin.json
bin/myplugin_linux_amd64     # backend (optional)
ui/index.js                  # UI module (optional)
```

Release assets:

```
myplugin_1.2.0_linux_amd64.tar.gz
myplugin_1.2.0_linux_arm64.tar.gz
checksums.txt                # sha256sum output for the archives
```

virtdock picks the asset ending in `_<os>_<arch>.tar.gz` (Go's `GOOS` and
`GOARCH` names) from the latest release. The release tag is the version
(`v1.2.0`) and must match `version` in `plugin.json`.

### plugin.json

```json
{
	"id": "myplugin",
	"name": "My plugin",
	"version": "1.2.0",
	"description": "One or two sentences for the plugin list.",
	"homepage": "https://github.com/me/my-plugin",
	"minVirtdock": "0.0.11",
	"backend": { "command": "bin/myplugin_{os}_{arch}", "args": [] },
	"ui": {
		"module": "ui/index.js",
		"styles": [],
		"nav": [{ "id": "main", "label": "My plugin", "path": "myplugin", "icon": "plug", "order": 60, "role": "viewer" }],
		"pages": [{ "path": "myplugin", "title": "My plugin", "role": "viewer" }],
		"nodeTabs": [{ "id": "info", "label": "My tab", "icon": "plug", "order": 60, "role": "viewer" }],
		"widgets": [{ "id": "summary", "size": "lg-4", "order": 60, "role": "viewer" }]
	}
}
```

| Field | |
| --- | --- |
| `id` | 2–40 characters: lowercase letters, digits, dashes; starts with a letter |
| `version` | Semantic version |
| `minVirtdock` | Installing on an older virtdock is refused |
| `backend.command` | Path inside the package; `{os}` and `{arch}` are replaced |
| `ui.module` | ES module, see [UI](#ui) |
| `ui.styles` | Stylesheets to add to the page (optional) |
| `nav[].path` | Page path: the link goes to `/plugins/<path>` |
| `nav[].icon`, `nodeTabs[].icon` | One of virtdock's icon names, e.g. `plug`, `shield`, `download`, `server`, `activity` |
| `widgets[].size` | Dashboard grid width: `lg-3` … `lg-12` |
| `role` | Least role that sees the entry: `viewer`, `operator` or `admin` |

### Backend

virtdock starts the backend with the package directory as its working
directory and these environment variables:

| Variable | |
| --- | --- |
| `VIRTDOCK_PLUGIN_ADDR` | `127.0.0.1:<port>` to listen on |
| `VIRTDOCK_PLUGIN_SECRET` | Every request from virtdock carries it in `X-Virtdock-Plugin-Secret`; refuse requests without it |
| `VIRTDOCK_PLUGIN_DATA` | Directory for the plugin's files; kept across updates, but on one machine only. Keep data in the storage API below instead |
| `VIRTDOCK_PLUGIN_ID`, `VIRTDOCK_PLUGIN_VERSION` | |
| `VIRTDOCK_API_URL`, `VIRTDOCK_API_TOKEN` | virtdock's API, for `Authorization: Bearer <token>` |
| `VIRTDOCK_VERSION` | |

The backend must:

- answer `GET /healthz` with 200 once it's ready (virtdock waits up to 20
  seconds);
- exit on `SIGTERM` (it's killed after 5 seconds).

If it exits, virtdock restarts it, waiting longer after each crash (up to a
minute). Its standard output and error are the logs shown in the UI.

Browser requests to `/api/plugins/<id>/<path>` are forwarded to the backend
as `/<path>`. Server-sent events and streaming work. The user is in
`X-Virtdock-User`: base64url (unpadded) JSON,
`{"id":"…","login":"…","name":"…","role":"admin"}`. Check the role
yourself before doing anything that needs more than `viewer`.

Calling virtdock: everything in [the API](api.md) works with the token.
POST, PUT and DELETE requests need the header `X-Requested-With: virtdock`.
These endpoints are only for plugins:

| | | |
| --- | --- | --- |
| POST | `/api/nodes/{id}/exec` `{command, timeoutSeconds}` | Runs a shell command on the node as virtdock's SSH user; returns `{output, error}`. Timeout up to 2 hours. Only SSH and local nodes (`capabilities.exec`) |
| GET | `/api/plugin-data?prefix=runs/` | The plugin's stored values whose keys start with the prefix: `[{"key": "runs/1", "value": …}]`, sorted by key |
| GET | `/api/plugin-data/{key}` | One value (JSON), or 404 |
| PUT | `/api/plugin-data/{key}` | Stores the body, a JSON document of up to 4 MiB |
| DELETE | `/api/plugin-data/{key}` | |

**The storage API** keeps a plugin's data in virtdock's database, so it is the same on
every virtdock instance. With [several instances](cluster.md), plugins run on whichever one
leads, and that can change, so a file in `VIRTDOCK_PLUGIN_DATA` may not be there next time.
Keys are names like `config` or `runs/2026-12-20-0001`: letters, digits and `. _ : @ -`,
in parts separated by `/`, up to 200 characters. Each plugin sees only its own keys, and
they are deleted when the plugin is removed. An older virtdock answers 404 to
`GET /api/plugin-data`, and a plugin can fall back to files there.

Long tasks: poll `GET /api/jobs` for the job that `migrate` returns.

### UI

`ui.module` is loaded with `import()` in the browser. Its default export
has a `mount` function, called for every page, node tab and widget the
plugin declares:

```js
export default {
	mount(target, { kind, id, props, host }) {
		// kind: "page" | "nodeTab" | "widget"
		// id:   the page path, tab id or widget id from plugin.json
		// props.node: the node, for node tabs
		target.textContent = `Hello ${host.user?.name}`;
		return {
			update(props) {},   // optional: props changed (another node)
			destroy() {}        // optional: unmounted
		};
	}
};
```

`host` gives the module what it needs from virtdock:

| | |
| --- | --- |
| `host.version` | `1`; bumped on incompatible changes |
| `host.plugin` | `{id, name, version}` |
| `host.user`, `host.can(role)` | The signed-in user and a role check |
| `host.api.get/post/put/del(path, body?)` | virtdock's API (`/api/...`) as the user |
| `host.backend.get/post/put/del(path, body?)` | The plugin's backend; paths relative to `/api/plugins/<id>` |
| `host.nodes`, `host.jobs`, `host.subscribe(fn)` | Live nodes and jobs; `subscribe` calls `fn` on every change and returns an unsubscribe function |
| `host.navigate(href)`, `host.toast(kind, msg)` | Navigation and notifications (`info`, `success`, `warning`, `error`) |
| `host.theme` | `"light"` or `"dark"` |

Bundle your own framework (Svelte, Preact, plain DOM). Use virtdock's CSS
for a consistent look: classes such as `card`, `card-header`, `card-body`,
`btn` (`primary`, `ghost`, `danger`, `sm`, `icon`), `badge`, `alert`, `seg`,
`input`, `empty`, and variables such as `--surface`, `--border`, `--text`,
`--text-muted`, `--accent`, `--good`, `--warning`, `--critical`,
`--radius`. They follow the user's theme.

Styles that your components inject share the page with virtdock's and
other plugins'. With Svelte, prefix their ids with your plugin's ID: Svelte
derives the ids from file names, so two plugins that both have a
`Page.svelte` would otherwise share one id, and the second plugin's styles
would be dropped.

```js
// vite.config.js
svelte({ compilerOptions: { css: 'injected', cssHash: ({ hash, filename }) => `myplugin-${hash(filename)}` } })
```

### Develop

Add your checkout to `plugins.dev` (or pass `--plugin-dev dir1,dir2`) and
restart virtdock. It loads the plugin from there instead of from a release,
and doesn't cache its UI. Rebuild the UI and reload the page. Rebuild the
backend and press **Restart** on the plugin page.

With virtdock's `make dev`, plugin checkouts next to the virtdock
repository (any `../<dir>` with a `plugin.json`) are built with their own
`make dev` and loaded this way. `make dev PLUGINS=../alerts` picks which;
`make dev PLUGINS=` runs none.

### Built into virtdock

Changes that belong in virtdock itself use the compiled-in plugin API
instead; see [Extending](api.md#extending).
