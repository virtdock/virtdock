# Nodes and images

## Connecting nodes

| URI                                       | Transport                       | Logs / terminal / power |
| ----------------------------------------- | ------------------------------- | ----------------------- |
| `ssh://user@host:22`, `my-alias`          | SSH, honours `~/.ssh/config`    | ✔                       |
| `qemu+ssh://user@host/system`             | same as above                   | ✔                       |
| `local`, `unix:///path/to/libvirt-sock`   | virtdock runs on the host       | ✔                       |
| `tcp://host:16509`, `qemu+tcp://…`        | plain libvirtd TCP              | ✘                       |
| `mock://name`                             | simulated host for demos        | simulated               |

Over SSH, virtdock forwards the remote libvirt socket (`/var/run/libvirt/libvirt-sock`, falling
back to `virtqemud-sock`). If the host refuses unix-socket forwarding, it falls back to
`virt-ssh-helper` / `nc -U`, as libvirt itself does, and logs this once per node. That is
normal on SELinux hosts (Fedora, RHEL, Alma, Rocky): the policy doesn't let `sshd` open the
libvirt sockets, whatever `AllowStreamLocalForwarding` says. No action is needed; virtdock then
uses the helper for that node without retrying the socket. The same SSH connection carries shell
commands (logs, firewall, power), terminals and the tunnel to VNC consoles.

### Adding and editing nodes

**Nodes → Add node** either sets up a new machine with one command (it installs libvirt,
creates the `virtdock` user with virtdock's SSH key and adds itself; see
[node-setup.md](node-setup.md#the-quick-way-one-command)), or connects a host that's ready, by
its URI.

Later, **Edit** on the node's page renames it, or changes its description, URI, identity file,
migration URI or the boot-start option. Its ID, and so its address (`/nodes/<id>`), placement
rules and history, stay the same. A new URI or identity file reconnects the node (not while a
migration on it runs); its VMs keep running. Nodes from the config file are changed there.

### Requirements on each node

To prepare a new host step by step (OS, libvirt, user, SSH key), see
[node-setup.md](node-setup.md).

- The SSH user can access libvirt: root, or a member of the `libvirt` group.
- Host keys are verified against `~/.ssh/known_hosts` (or `ssh.knownHostsFiles`) and virtdock's
  own `<dataDir>/known_hosts`. Connect once with `ssh`, or set `ssh.acceptNewHostKeys: true`
  (trust on first use). Hosts set up with the setup command report their keys. virtdock
  records the keys it trusts in the database, shared by all instances, and writes them to
  `<dataDir>/known_hosts`.
- Auth uses ssh-agent, `~/.ssh/id_*`, `ssh.identityFiles`, and virtdock's own key,
  `<dataDir>/ssh/id_ed25519`, which it creates at its first start (its public key is under
  **Nodes → Add node**). The key is also stored in the [database](database.md), which wins
  if the two differ, so every virtdock sharing a database uses the same key. Keep the
  database (or `<dataDir>`) when you move or reinstall virtdock, or hosts set up with that key
  no longer let it in. Passphrase-protected keys must be loaded in the agent.
- `ProxyJump` from `~/.ssh/config` is supported.
- Host restart / shutdown runs `systemctl reboot|poweroff`: as root, or via passwordless `sudo`
  (`youruser ALL=(root) NOPASSWD: /usr/bin/systemctl reboot, /usr/bin/systemctl poweroff`).
- The logs view reads `journalctl`; the user needs to be in `systemd-journal` (or `adm`) to see
  system logs. The notifications bell needs the same access to show libvirt errors such as a VM
  that didn't start at boot, and to start such VMs once their storage is ready; without it, the
  bell shows one warning for the node instead.
- The serial console runs `virsh console` on the node (package `libvirt-clients` / `libvirt-client`).
- The firewall tab uses `firewall-cmd`. Over SSH, polkit refuses even read-only queries from
  users other than root ("Authorization failed"), so reading and changing rules needs root or
  passwordless `sudo` for `firewall-cmd`. A rule limited to that command is enough:
  `youruser ALL=(root) NOPASSWD: /usr/bin/firewall-cmd`. The tab shows the exact line for the
  node when it is missing.
- The host interface list uses `ip -j addr` (iproute2).
- Optional features are only offered when the host supports them (read from libvirt's domain
  capabilities):
  - TPM needs `swtpm`.
  - UEFI / Secure Boot needs OVMF / AAVMF firmware.
  - virtiofs needs `virtiofsd`; virtiofs also switches the VM to shared memory.
- Shared directories (VM → Shared directories) come from a host directory or from a storage
  pool. An NFS share added as a `netfs` pool is mounted by libvirt at boot, so it's the way to
  share NAS storage with a VM; turn on the pool's autostart, and with "start VMs that didn't
  start at boot" virtdock also waits for it. S3, CephFS or SMB: mount them on the host
  (`rclone mount`, `s3fs`, `mount -t ceph`, `mount -t cifs`) and share the mount point, or mount
  them inside the VM.
- Internal snapshots need qcow2 disks and don't work with UEFI VMs that use raw NVRAM. For those,
  virtdock takes external snapshots instead (overlay files next to each disk, and a memory file
  next to the first disk while the VM runs). Revert and delete work for both kinds.

## Images (ISO, USB and disk images)

Wherever you pick an image (the create wizard, adding a disk, USB drive or CD/DVD drive,
inserting media, or the Storage tab), you can also add one:

- **Upload file…** streams the file from the browser into the chosen storage pool through
  libvirt's volume upload API. This works over SSH, local and TCP connections without shell
  access, and nothing is buffered on the virtdock host. Keep the page open until the upload
  finishes.
- **Download from URL…** runs on the virtdock server as a background job, with progress and
  cancel, and streams straight into the pool. Downloads from loopback and link-local addresses
  (such as cloud metadata) are refused; LAN addresses are allowed, so local mirrors work. The file
  goes internet → virtdock → node, so if virtdock runs far from the node, big images travel twice.
- **Compressed images** (`.xz`, `.gz`, `.bz2`, `.zst`, e.g. `Fedora-*.raw.xz`) are decompressed
  on the fly. Compressed files, and downloads without a known size, need a file-based pool
  (dir, fs or netfs) because the final size isn't known upfront.
- **The format is detected from the content.** A qcow2 file named `.img` (as Ubuntu cloud images
  are) is stored as `.qcow2`, because volume names can't change later.
- Images stay in the pool for later VMs.

To boot from a USB image (e.g. a `dd`-able installer `.img`), add it under
**Disks → Add disk → USB drive** and tick **Boot from this device first**. This switches the VM
to per-device boot order. The Settings tab shows that order and can switch back to boot order by
device type.

## Migration

How migration works, what each node needs and what a VM needs to be able to move, including
shared storage over NFS: [Migrating VMs between nodes](migration.md).
