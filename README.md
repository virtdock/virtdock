# <img src="docs/logo.svg" width="32" height="32" alt=""> virtdock

A web UI for libvirt / KVM hosts. One dashboard for all your hypervisors: live metrics, VM
consoles, storage, networking, and VM migration between hosts.

> **Status:** early draft. Expect breaking changes. Before you point it at production hosts, read
> [What virtdock runs on your hosts](#what-virtdock-runs-on-your-hosts).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/overview.dark.svg">
  <img alt="What runs where: the browser talks to virtdock, which reaches each libvirt host over SSH, TCP or a local socket" src="docs/images/overview.excalidraw.svg">
</picture>

virtdock is a single Go binary with the web UI built in. It talks to libvirtd on each host over
SSH (or TCP, or a local socket), so nothing needs to be installed on the hosts beyond libvirt
itself.

## What it does

- **Dashboard** of every host: CPU, memory, VMs, recent activity and journal warnings.
- **Hosts:** metrics, logs, a terminal, virtual networks, storage pools, firewalld zones, and
  restart / shut down.
- **VMs:** start / stop, graphical and serial consoles in the browser, disks (including bootable
  USB and CD/DVD), network interfaces, snapshots, PCI / USB passthrough, shared folders, settings,
  and a raw XML editor.
- **Create VM wizard** with OS presets: install from an ISO, a disk image or PXE, with BIOS / UEFI,
  Secure Boot and TPM.
- **Images:** upload an ISO or disk image from the browser, or download one from a URL into a
  storage pool. `.xz`, `.gz`, `.bz2` and `.zst` images are decompressed on the fly.
- **Migration** between hosts, live or offline, with shared or copied storage.
- **Sign-in** with OAuth / OIDC (Keycloak, GitHub, Google…) or the host's own accounts (PAM).
- Works on phones and tablets; light and dark themes.

## Try it

You only need Docker. The demo has two simulated hosts, so there is no need for a libvirt host:

```sh
git clone https://github.com/virtdock/virtdock.git && cd virtdock
docker compose up -d
```

Open <http://127.0.0.1:8080>. Stop it with `docker compose down`.

The demo lets everyone in without signing in, so it listens on `127.0.0.1` only. To add your own
hosts, put an SSH key in [deploy/compose/ssh/](deploy/compose/ssh/README.md) and add the host in
the UI (**Nodes → Add node**, e.g. `ssh://virtdock@hv1.lan`). The config is
[deploy/compose/virtdock.yaml](deploy/compose/virtdock.yaml), and
[compose.yaml](compose.yaml) shows how to manage the Docker host's own libvirt (Linux).

## Install

| Where                        | How |
| ---------------------------- | --- |
| **On a Linux host**          | `.deb` / `.rpm` from [Releases](https://github.com/virtdock/virtdock/releases) (amd64, arm64): a systemd service that signs in with the host's accounts. See [Linux host](#linux-host). |
| **Docker / Docker Compose**  | Image `ghcr.io/virtdock/virtdock` (amd64, arm64). It reads `/etc/virtdock/virtdock.yaml` and keeps its state in `/data`. Start from [compose.yaml](compose.yaml). |
| **Kubernetes**               | Helm chart, published as an OCI artifact. It is exposed through a Gateway API HTTPRoute; see the [chart README](charts/virtdock/README.md). |

```sh
helm install virtdock oci://ghcr.io/virtdock/helm/virtdock \
  --namespace virtdock --create-namespace -f values.yaml
```

Chart version `X` deploys image version `X`. Both come from the release tag.

### Linux host

```sh
sudo apt install ./virtdock_<version>_amd64.deb          # Debian 10+, Ubuntu 20.04+
sudo dnf install ./virtdock-<version>-1.x86_64.rpm       # Fedora, RHEL 8+
sudo systemctl enable --now virtdock
journalctl -u virtdock | grep setupToken                 # to become the first admin
```

The package installs a hardened systemd service that runs as the unprivileged user `virtdock`,
the config `/etc/virtdock/virtdock.yaml` and the PAM service `/etc/pam.d/virtdock`. By default
it listens on `127.0.0.1:8080` (`ssh -L 8080:127.0.0.1:8080 host` to reach it), manages this
host through the libvirt socket, and lets members of `libvirt`, `sudo` or `wheel` sign in with
their password.

- Before opening it to the network, set `listen` and turn on HTTPS (`tls:` in the config, or a
  reverse proxy with `trustProxy: true`). Passwords are only accepted over HTTPS or from the
  host itself, and not through a proxy unless `trustProxy` is set.
- On Fedora and RHEL only root can read `/etc/shadow`. Use OAuth sign-in there, or let the
  service run as root with
  [root.conf.example](deploy/systemd/virtdock.service.d/root.conf.example) (installed in
  `/usr/share/doc/virtdock/`), which also allows host power and firewall changes on this host.

## Configure

Everything is in one YAML file. [config.example.yaml](config.example.yaml) documents every key.
The essentials:

```yaml
listen: 127.0.0.1:8080
nodes:                                  # more can be added in the UI
  - name: hv1
    uri: ssh://virtdock@hv1.lan         # the user needs access to libvirt (libvirt group)
auth:
  providers:                            # or auth.local.mode: pam, with a PAM build
    - id: keycloak
      type: oidc
      issuer: https://keycloak.example.com/realms/homelab
      clientID: virtdock
      clientSecret: ${KEYCLOAK_CLIENT_SECRET}   # ${VAR} is read from the environment
      allowedGroups: [virtdock-admins]
```

- **Without any sign-in** (`auth.local.mode: none`), everyone who reaches virtdock is an admin
  acting as the OS user running it. It only allows that on a loopback address.
- **Setting up a new host** (installing Debian, Ubuntu or Fedora and libvirt, the `virtdock`
  user and its SSH key, bridges, migration): [docs/node-setup.md](docs/node-setup.md).
- **Host requirements** (SSH keys, sudo for power and firewall, UEFI / TPM packages):
  [docs/nodes.md](docs/nodes.md).
- **Images and migration** (how uploads work, migration storage modes):
  [docs/nodes.md](docs/nodes.md#images-iso-usb-and-disk-images).

## Who can do what

Signing in proves who someone is; a role decides what they may do. Everyone who signs in for
the first time is **pending** and sees nothing until an admin approves them in
**Settings → Users**.

| Role         | May |
| ------------ | --- |
| **viewer**   | See hosts, VMs, metrics, the event log and jobs |
| **operator** | Also start, stop, create, change, snapshot and migrate VMs, use VM consoles, and manage volumes. Disks and ISOs must come from a storage pool, and interfaces from a libvirt network |
| **admin**    | Also add and remove hosts, host terminal, power, firewall and journal, networks, storage pools, raw XML, host paths, host bridges and macvtap, shared directories and passthrough devices, and users |

The first admin either comes from the config (`adminUsers` / `adminGroups` on a provider or on
`auth.local`), or enters the one-time **setup token** that virtdock logs (`setupToken=…`) while
it has no admin. Every request is checked on the server; the UI only hides what a role cannot
use.

Operators can use every volume in every storage pool, so don't define pools over host
directories or volume groups that hold more than VM images (a `dir` pool on `/`, a `logical`
pool on the host's own volume group). To let operators put VMs on a host bridge, define a
libvirt network for it (`<forward mode="bridge"/>`). Images that operators attach can't use a
qcow2 backing file, and imports of qcow2 images with a backing or external data file are
refused.

## What virtdock runs on your hosts

Almost everything goes through the libvirt API. virtdock runs these commands on a host, over
the node's SSH connection or locally for the local node, as the SSH user (the user running
virtdock, for the local node):

| Command | Why | Who can trigger it | Privileges |
|---|---|---|---|
| `virt-ssh-helper` or `nc -U` on the libvirt socket | Reach libvirt when `sshd` doesn't allow socket forwarding | anyone viewing the host | `libvirt` group |
| `cat /proc/loadavg /proc/uptime /proc/net/dev` | Host metrics | anyone viewing the host | none |
| `ip -j -d addr show` | List host interfaces | anyone viewing the host | none |
| `journalctl --no-pager -q -o json -n N [-p P] [-u UNIT]` | Logs tab | admin | `systemd-journal` or `adm` for system logs |
| `virsh -c URI console --force VM` | VM serial console | operator | `libvirt` group |
| `firewall-cmd` (`--state`, `--list-all`, `--add/remove-service/port`, with and without `--permanent`) | Firewall tab | read: anyone viewing the host; change: admin | root or passwordless sudo for `firewall-cmd` |
| `systemctl reboot` / `systemctl poweroff` | Host power | admin | root or passwordless sudo for `systemctl` |
| a login shell | Host terminal | admin | whatever the SSH user has |

- virtdock never asks for or stores a sudo password. A privileged command runs directly when
  the SSH user is root, through `sudo -n` when sudo allows that exact command, and otherwise as
  the SSH user, which firewalld and systemd then refuse. Grant only what you use, for example:

  ```
  # /etc/sudoers.d/virtdock
  ops ALL=(root) NOPASSWD: /usr/bin/firewall-cmd, /usr/bin/systemctl reboot, /usr/bin/systemctl poweroff
  ```

- Commands are fixed strings. The values a user can put in them (zone, service, port, unit,
  line count, VM name) are checked against strict patterns or quoted, and libvirt URIs that
  would make libvirtd run a program (`command=`, `netcat=`) are rejected.
- The **host terminal** is a full shell as the SSH user. Anyone who is admin in virtdock can do
  everything that user can. Use a dedicated SSH user that is only in the `libvirt` group (plus
  the sudoers rule above if you want firewall and power), not root.
- The packaged systemd service runs with `NoNewPrivileges=yes`, so sudo can't work for the
  **local** node. Manage that host over SSH as a dedicated user, or use
  [root.conf.example](deploy/systemd/virtdock.service.d/root.conf.example).

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/architecture.dark.svg">
  <img alt="Code architecture: the SvelteKit UI on top of internal/api, internal/node, the hv driver and the transports" src="docs/images/architecture.excalidraw.svg">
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
- **`internal/hv`**: the driver interface. The real implementation speaks the libvirt RPC
  protocol in pure Go ([go-libvirt](https://github.com/digitalocean/go-libvirt), no cgo); the
  mock implementation powers the demo.
  - **`internal/virt`** converts libvirt XML to the API models and back.
  - **`internal/hostcfg`** runs commands for what libvirt doesn't manage (firewall, host
    interfaces).
- **`internal/transport`**: how a host is reached: SSH, a unix socket, TCP or mock. Over SSH, one
  connection carries libvirt RPC, shell commands, terminals and the VNC tunnel.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/dataflow.dark.svg">
  <img alt="Data flow: actions go from the browser down to libvirtd; results come back as events over SSE" src="docs/images/dataflow.excalidraw.svg">
</picture>

Actions and updates travel separately. An action, such as starting a VM, is a POST that goes down
the stack to libvirtd. The result comes back as a libvirt event that is streamed to **every** open
browser, so all users see the same state.

The diagrams are `.excalidraw.svg` files with the drawing embedded: open them in
[excalidraw.com](https://excalidraw.com) or the VS Code Excalidraw extension to edit them.
Afterwards run `node docs/images/theme.mjs`, which makes them transparent and writes the
`.dark.svg` variants that GitHub shows in dark mode. The
API is listed in [docs/api.md](docs/api.md), which also covers plugins.

## Development

You need Go, Node and helm. For the container targets, you also need Docker.

```sh
make dev        # backend on :8080 + Vite with hot reload on http://localhost:5173
make precheck   # everything CI checks: lint, tests, builds, chart, gosec, govulncheck, npm audit
make help       # all targets
```

`make dev` uses `./config.yaml` (git-ignored; missing means no nodes), and saves nodes you add in
the UI there. `make compose-up` runs the Docker Compose demo built from your checkout.

### Releasing

Create a GitHub release with a new tag `vX.Y.Z`, or push the tag:

```sh
git tag v0.1.0 && git push origin v0.1.0
```

[release.yml](.github/workflows/release.yml) runs `make precheck`, then publishes everything with
the version from the tag:

- the image `ghcr.io/virtdock/virtdock:0.1.0` (plus `:0.1` and `:latest`);
- the chart `oci://ghcr.io/virtdock/helm/virtdock` 0.1.0;
- `.deb` and `.rpm` packages, binaries and checksums on the GitHub release.

A tag like `v0.2.0-rc.1` makes a pre-release, which doesn't move `:latest`.

## License

Apache-2.0
