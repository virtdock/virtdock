# HTTP API and extending virtdock

The web UI uses only this API. Requests that change state must send the header
`X-Requested-With: virtdock` (CSRF protection), and every route except `/api/healthz`,
`/api/readyz` and the sign-in routes needs a session.

Each route needs a role (see [Who can do what](../README.md#who-can-do-what)): reads need
**viewer**, changes need **operator**, and routes that reach the host itself need **admin**.
The full list is in [internal/api/policy.go](../internal/api/policy.go). A missing role is
`403 {"error": "this needs the admin role"}`; pending users get 403 everywhere except
`/api/auth/me` and `/api/auth/claim`.

## Endpoints (selection)

| Method | Path                                          |                                   |
| ------ | --------------------------------------------- | --------------------------------- |
| GET    | `/api/healthz`                                | liveness, no sign-in needed       |
| GET    | `/api/readyz`                                 | readiness: 503 while this instance stops ([cluster.md](cluster.md)) |
| GET    | `/api/cluster`                                | admin: the virtdock instances, the leader, and which instance polls each node |
| GET    | `/api/nodes`, `/api/nodes/{id}`               | node summaries                    |
| PATCH  | `/api/nodes/{id}` `{name, uri, description, identityFile, migrationURI, autostartRetry}` | admin: rename a node or change its connection (the ID stays; a new `uri` reconnects) |
| GET    | `/api/nodes/{id}/config`                      | admin: the node's settings, for editing |
| GET    | `/api/nodes/{id}/metrics?since=`              | recent metrics in memory, newer than `since` (ms) |
| GET    | `/api/nodes/{id}/metrics?from=&to=&points=`   | metrics over a range (ms), averaged from the database when memory doesn't reach back ([database.md](database.md#metric-history)) |
| GET    | `/api/nodes/{id}/domains`                     | VMs                               |
| GET    | `/api/nodes/{id}/create-options`              | host capabilities, pools, networks, ISOs |
| POST   | `/api/nodes/{id}/domains[?dryRun=true]`       | create a VM (dry run returns the XML). A disk `{mode: "copy", source}` copies an image into a new volume; `cloudInit: {mode: simple\|custom, simple \| userData, networkConfig}` adds a seed CD ([cloud-init.md](cloud-init.md)) |
| POST   | `/api/cloud-init/validate` `{userData, networkConfig}` | operator: check against cloud-init's schema; issues by line |
| POST   | `/api/cloud-init/render` (simple settings)    | operator: the user-data and network-config they make, and field errors |
| GET, PATCH, DELETE | `/api/nodes/{id}/domains/{vm}[?storage=true]` | VM detail / change settings / delete |
| GET, PUT | `/api/nodes/{id}/domains/{vm}/xml`          | raw domain XML                    |
| GET    | `/api/nodes/{id}/domains/{vm}/metrics?since=` | VM metric history; `from=&to=&points=` as for nodes |
| POST, DELETE | `…/{vm}/disks[/{target}]`, `…/interfaces[/{mac}]`, `…/filesystems[/{tag}]`, `…/hostdevs[/{dev}]` | devices |
| PUT    | `…/{vm}/disks/{target}/media`, `…/{vm}/interfaces/{mac}/link` | CD/DVD media, link state |
| GET, POST, DELETE | `…/{vm}/snapshots[/{snap}]`, POST `…/snapshots/{snap}/revert` | snapshots |
| WS     | `…/{vm}/vnc`, `…/{vm}/serial`                 | graphical / serial console        |
| GET, POST | `/api/nodes/{id}/networks`, POST `…/networks/{net}/{start\|stop\|autostart\|noautostart\|delete}` | virtual networks |
| GET, POST | `/api/nodes/{id}/pools`, `…/pools/{pool}/volumes`, DELETE `…/volumes/{vol}` | storage |
| GET    | `…/pools/{pool}/import-check?name=`           | validate a name before uploading  |
| POST   | `…/pools/{pool}/upload?name=` (raw body)      | upload an image (decompresses .xz/.gz/.bz2/.zst) |
| POST   | `…/pools/{pool}/download` `{url, name?}`      | download job; `result` = volume path |
| POST   | `/api/jobs/{job}/cancel`                      | cancel a running job (your own; admins any). While an instance stops, new jobs get 503 with `Retry-After` |
| GET    | `/api/nodes/{id}/devices`, `/api/nodes/{id}/interfaces` | host PCI/USB devices, host NICs |
| GET, POST | `/api/nodes/{id}/firewall`                 | firewalld zones                   |
| POST   | `/api/nodes/{id}/domains/{vm}/{action}`       | start, shutdown, reboot, forceoff, suspend, resume |
| POST   | `/api/nodes/{id}/domains/{vm}/migrate`        | `{target \| destURI, live, persistent, undefineSource, copyStorage: ""\|all\|inc, diskPools: {vda: pool}, deleteSourceDisks}` |
| GET    | `/api/nodes/{id}/domains/{vm}/migrate-plan?target=&pools=vda:pool,…` | what a move to `target` does with each disk; pick target pools |
| GET    | `/api/nodes/{id}/logs?priority=&unit=&lines=` | admin: host journal               |
| POST   | `/api/nodes/{id}/power`                       | `{action: reboot\|poweroff}`      |
| WS     | `/api/nodes/{id}/terminal`                    | PTY shell                         |
| GET    | `/api/notifications`                          | problems that need someone to act (the bell), open first |
| POST   | `/api/notifications/{id}/dismiss`, `/api/notifications/dismiss-all` | operator: dismiss for everyone; it reopens if it happens again. Plugin tokens may pass `{by}` to name the user |
| POST   | `/api/node-setup/tokens`                      | admin: a one-time setup command for a new node (`token`, `expires`, `publicKey`, `pin`) |
| GET    | `/api/ssh-key`                                | admin: virtdock's own public SSH key |
| GET    | `/api/node-setup/script`, `/api/node-setup/bin/virtdock-node_linux_{amd64,arm64}` | no sign-in: the setup script and `virtdock-node` it downloads |
| GET    | `/api/node-setup/key?token=`                  | with a setup code: virtdock's public key |
| POST   | `/api/node-setup/enroll`                      | with a setup code (once): `{token, name, address, port, user, hostKeys, os}`; trusts the host keys and adds the node |
| GET    | `/api/events`                                 | SSE: `nodes`, `node`, `log`, `job`, `domain`, `notification` |
| GET    | `/api/logs`                                   | activity log, merged with journal warnings for admins |
| GET    | `/api/auth/config`, `/api/auth/me`            | sign-in options (`setup`: no admin yet), the signed-in user and role |
| POST   | `/api/auth/claim` `{token}`                   | become the first admin with the setup token |
| GET    | `/api/auth/providers`                         | admin: sign-in setup, callback URLs and rules |
| GET    | `/api/users`                                  | admin: users and roles            |
| PATCH  | `/api/users/{uid}` `{role}`                   | admin: set `pending`, `viewer`, `operator` or `admin` |
| POST   | `/api/users/{uid}/signout`                    | admin: end all of the user's sessions |
| DELETE | `/api/users/{uid}`                            | admin: forget the user (signs them out) |
| GET    | `/api/plugins`                                | UI contributions of built-in and installed plugins |
| GET    | `/api/plugins/installed`, `/api/plugins/catalog` | admin: installed plugins with update status; plugins on offer |
| POST   | `/api/plugins/install` `{source}`             | admin: install the latest release of a GitHub repository (job) |
| POST   | `/api/plugins/update` `{ids}`, `/api/plugins/remove` `{ids}` | admin: update or remove these plugins |
| POST   | `/api/plugins/enable` `{ids, enabled}`        | admin: start or stop these plugins |
| POST   | `/api/plugins/check`                          | admin: look for new releases now |
| POST   | `/api/plugins/installed/{id}/restart`, GET `…/logs` | admin: restart a plugin; its recent output |
| any    | `/api/plugins/{id}/…`                         | forwarded to the plugin's backend ([plugins.md](plugins.md)) |
| POST   | `/api/nodes/{id}/exec` `{command, timeoutSeconds}` | plugins only: run a command on the node |

## Extending

Plugins installed at runtime (from GitHub releases, managed under Settings → Plugins) are
described in [plugins.md](plugins.md). Changes built into virtdock itself use these hooks:

- **Backend:** implement `plugin.Plugin` and call `plugin.Register` from `init()`. Your routes are
  served under `/api/plugins/<id>/` behind authentication, and the manifest appears in
  `GET /api/plugins`.
- **Frontend:** write a `UIPlugin` (`web/src/lib/plugins/`) and add it in `plugins/index.ts`. It
  can add navigation entries, dashboard widgets, node detail tabs, pages under `/plugins/<path>`,
  and colour schemes. virtdock's own dashboard and tabs are registered the same way
  ([core.ts](../web/src/lib/plugins/core.ts)).
- **Hypervisors:** `internal/hv.Driver` isolates libvirt specifics; the mock driver is a second
  implementation.
