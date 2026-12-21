# Architecture

How virtdock is put together: what runs where, how the code is layered, and how actions and
updates flow between the browser and the hosts.

## What runs where

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/overview.dark.svg">
  <img alt="What runs where: the browser talks to virtdock, which reaches each libvirt host over SSH, TCP or a local socket" src="images/overview.excalidraw.svg">
</picture>

virtdock is a single Go binary with the web UI built in. It talks to libvirtd on each host over
SSH (or TCP, or a local socket), so nothing needs to be installed on the hosts beyond libvirt
itself. Its state is in a database: SQLite in the data directory, or Postgres
([database.md](database.md)). With Postgres, several virtdock instances can share the work
behind a load balancer ([cluster.md](cluster.md)). What it does run on a host is listed in
[What virtdock runs on your hosts](../README.md#what-virtdock-runs-on-your-hosts).

## Code layers

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/architecture.dark.svg">
  <img alt="Code architecture: the SvelteKit UI on top of internal/api, internal/node, the hv driver and the transports" src="images/architecture.excalidraw.svg">
</picture>

How the layers divide the work, from the browser down:

- **`web/`**: a SvelteKit (Svelte 5) single-page app, compiled and embedded in the binary.
  - `lib/api.ts` is the REST client.
  - `lib/stores/live` holds the live state, fed by one Server-Sent Events stream.
- **`internal/api`**: HTTP. It serves the REST API, the SSE stream, and WebSockets for terminals
  and consoles. Every request passes **`internal/auth`** first.
- **`internal/node`**: the core. It keeps one connection per host alive, reconnecting with
  backoff, and samples metrics every `pollInterval`. It also runs long tasks (migration, image
  downloads) as cancellable jobs. Changes are published on **`internal/events`**.
- **`internal/cluster`**: lets several virtdock instances share the work. It tracks which
  instances are alive and which one leads, sends messages between them, and assigns each node
  to one instance, which polls it. With one virtdock it runs in memory. See
  [cluster.md](cluster.md).
- **`internal/store`**: the database (`sqlite` or `postgres`, in `store/sqlstore`): JSON documents
  by collection, and metric samples. **`internal/history`** keeps the 1-minute and 1-hour
  averages behind the graphs. **`internal/notifications`** is the bell.
- **`internal/plugin`**: runtime plugins. Each one is a separate process with its own UI; the leader
  instance runs them, and the API forwards their requests there.
- **`internal/hv`**: the driver interface. The real implementation speaks the libvirt RPC
  protocol in pure Go ([go-libvirt](https://github.com/digitalocean/go-libvirt), no cgo); the
  mock implementation powers the demo.
  - **`internal/virt`** converts libvirt XML to the API models and back.
  - **`internal/hostcfg`** runs commands for what libvirt doesn't manage (firewall, host
    interfaces).
- **`internal/transport`**: how a host is reached: SSH, a unix socket, TCP or mock. Over SSH, one
  connection carries libvirt RPC, shell commands, terminals and the VNC tunnel. It also holds
  virtdock's own SSH key.
- **`cmd/virtdock-node`** and **`internal/nodesetup`**: the setup command for a new host. It runs
  on that host, not in virtdock: it installs and configures libvirt per distribution family, then
  adds the host through `/api/node-setup/*` (`internal/api/nodesetup.go`) with a one-time code.

## Data flow

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="images/dataflow.dark.svg">
  <img alt="Data flow: actions go from the browser down to libvirtd; results come back as events over SSE" src="images/dataflow.excalidraw.svg">
</picture>

Actions and updates travel separately. An action, such as starting a VM, is a POST that goes down
the stack to libvirtd. The result comes back as a libvirt event that is streamed to **every** open
browser, so all users see the same state. With several instances, the event is also forwarded to
the others, so it reaches browsers connected to any of them.

## Editing the diagrams

The diagrams are `.excalidraw.svg` files with the drawing embedded: open them in
[excalidraw.com](https://excalidraw.com) or the VS Code Excalidraw extension to edit them.
Afterwards run `node docs/images/theme.mjs` from the repository root, which makes them
transparent and writes the `.dark.svg` variants that GitHub shows in dark mode.

The API is listed in [api.md](api.md), which also covers plugins.
