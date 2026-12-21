# <img src="docs/logo.svg" width="32" height="32" alt=""> virtdock

A web UI for libvirt / KVM hosts. One dashboard for all your hypervisors: live metrics, VM
consoles, storage, networking, and VM migration between hosts.

> **Status:** early draft. Expect breaking changes. Before you point it at production hosts, read
> [What virtdock runs on your hosts](#what-virtdock-runs-on-your-hosts).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/screenshots/dashboard.dark.webp">
  <img alt="The virtdock dashboard: nodes online, running VMs, CPU and memory across all hosts, charts per node, and the latest logs" src="docs/images/screenshots/dashboard.light.webp">
</picture>

virtdock is a single Go binary with the web UI built in. It talks to libvirtd on each host over
SSH (or TCP, or a local socket), so nothing needs to be installed on the hosts beyond libvirt
itself.

## What it does

- **Dashboard** of every host: CPU, memory, VMs, recent activity and journal warnings.
- **Hosts:** metrics, logs, a terminal, virtual networks, storage pools, firewalld zones, and
  restart / shut down. A new host is set up with one command that virtdock gives you (KVM,
  libvirt, a user with virtdock's own SSH key), and it adds itself.
- **VMs:** start / stop, graphical and serial consoles in the browser, disks (including bootable
  USB and CD/DVD), network interfaces, snapshots, PCI / USB passthrough, shared folders (from the
  host or an NFS storage pool), settings, and a raw XML editor.
- **Create VM wizard** with OS presets: install from an ISO, a disk image or PXE, with BIOS / UEFI,
  Secure Boot and TPM. Or start from a **cloud image** set up on its first boot with
  [cloud-init](docs/cloud-init.md): a simple form (account, SSH key, packages, fixed address), or
  your own cloud-config, checked against cloud-init's schema as you type. Talos machine configs too.
- **Images:** upload an ISO or disk image from the browser, or download one from a URL into a
  storage pool. `.xz`, `.gz`, `.bz2` and `.zst` images are decompressed on the fly.
- **Migration** between hosts: running VMs live, shut-off VMs with or without their disks. It
  suggests the storage mode from where the disks are, lets you pick the pool on the target for
  each disk (and delete the old disks after the move), recommends a CPU model all hosts can run,
  and warns about missing ISOs, networks or a full pool.
- **Notifications:** a bell for what needs someone to act, such as an unreachable host or a VM
  that didn't start at boot. When a VM didn't start because its NFS storage wasn't mounted yet,
  virtdock starts it once it is.
- **Hardware inventory** per host: system, BIOS, CPU, memory modules and PCI devices.
- **Sign-in** with OAuth / OIDC (Keycloak, GitHub, Google…) or the host's own accounts (PAM).
- Works on phones and tablets; light and dark themes.

## Screenshots

| | |
|---|---|
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/screenshots/node.dark.webp"><img alt="A host: CPU, memory, load and memory assigned to VMs, with charts and host details" src="docs/images/screenshots/node.light.webp"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/screenshots/vm.dark.webp"><img alt="A VM: live CPU, memory, disk and network, with system, storage and console details" src="docs/images/screenshots/vm.light.webp"></picture> |
| **A host** with its live metrics, and how much memory its VMs are given | **A VM** with live metrics, its disks, network and console |
| <picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/screenshots/create.dark.webp"><img alt="The create VM wizard with OS presets for Linux, Windows and BSD" src="docs/images/screenshots/create.light.webp"></picture> | <picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/screenshots/migrate.dark.webp"><img alt="The migrate dialog: target host, the disks and where they go, and the suggested storage mode" src="docs/images/screenshots/migrate.light.webp"></picture> |
| **Create VM** wizard with OS presets | **Migrate** to another host, with or without the disks |

GitHub shows them in light or dark mode, following your own setting.

## Try it

You only need Docker. The demo has two simulated hosts, so there is no need for a libvirt host:

```sh
git clone https://github.com/virtdock/virtdock.git && cd virtdock
docker compose up -d
```

Open <http://127.0.0.1:8080>. Stop it with `docker compose down`.

To see several virtdock instances share the work (Postgres, a load balancer, and one instance
stopping), run `make compose-cluster-up` instead: [docs/cluster.md](docs/cluster.md#trying-it-locally).

The demo lets everyone in without signing in, so it listens on `127.0.0.1` only. To add your own
hosts, add them in the UI (**Nodes → Add node**, e.g. `ssh://virtdock@hv1.lan`): virtdock logs
in with its own SSH key (shown in that dialog), or with one you put in
[deploy/compose/ssh/](deploy/compose/ssh/README.md). The config is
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
- **Setting up a new host**: **Nodes → Add node → Set up a new machine** gives one command for
  Debian, Ubuntu, Fedora, RHEL, Rocky, Alma and Arch Linux. It installs and configures libvirt,
  creates the `virtdock` user with virtdock's SSH key, adds the host, and leaves a list of what's
  left to do. The same by hand, and bridges: [docs/node-setup.md](docs/node-setup.md).
- **Host requirements** (SSH keys, sudo for power and firewall, UEFI / TPM packages) and
  **images** (how uploads and downloads work): [docs/nodes.md](docs/nodes.md).
- **Migration** (keys between nodes, CPU and QEMU compatibility, shared storage over NFS):
  [docs/migration.md](docs/migration.md).
- **Database**: SQLite in the data directory by default, nothing to set up; Postgres for a
  shared database. State files from an older virtdock are imported on first start, and
  `virtdock migrate` copies one database to another: [docs/database.md](docs/database.md).
- **Several instances** (Kubernetes replicas with an autoscaler, or the Linux package on more
  than one machine) share one Postgres database and split the work; any of them can stop at
  any time: [docs/cluster.md](docs/cluster.md).

## Who can do what

Signing in proves who someone is; a role decides what they may do. Everyone who signs in for
the first time is **pending** and sees nothing until an admin approves them in
**Settings → Users**.

| Role         | May |
| ------------ | --- |
| **viewer**   | See hosts, VMs, metrics, the event log and jobs |
| **operator** | Also start, stop, create, change, snapshot and migrate VMs, use VM consoles, and manage volumes. Disks and ISOs must come from a storage pool, and interfaces from a libvirt network |
| **admin**    | Also add, edit and remove hosts, host terminal, power, firewall and journal, networks, storage pools, raw XML, host paths, host bridges and macvtap, shared directories and passthrough devices, and users |

The first admin either comes from the config (`adminUsers` / `adminGroups` on a provider or on
`auth.local`), or enters the one-time **setup token** that virtdock logs (`setupToken=…`) while
it has no admin. Every request is checked on the server; the UI only hides what a role cannot
use. The exception is the new-host setup command: its script and binary download without
signing in, and the host adds itself with a one-time code that only an admin can create, valid
once and for an hour.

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

- The setup command for a new host (`virtdock-node`) is run by you, once, as root on that host;
  virtdock itself never runs it. What it changes is listed in
  [docs/node-setup.md](docs/node-setup.md#the-quick-way-one-command).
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

## Development

How the code is organised, with diagrams: [docs/architecture.md](docs/architecture.md). The API:
[docs/api.md](docs/api.md). Plugins, and how to write one: [docs/plugins.md](docs/plugins.md).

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
- `.deb` and `.rpm` packages, binaries, `virtdock-node` (the new-host setup command, which
  virtdock serves to new hosts) and checksums on the GitHub release.

A tag like `v0.2.0-rc.1` makes a pre-release, which doesn't move `:latest`.

## License

Apache-2.0
