# Migrating VMs between nodes

virtdock moves VMs between nodes: running VMs live, and shut-off VMs with or without their
disks. This page covers how that works, what each node needs, what a VM needs to be able to
move, and how to set up shared storage over NFS.

- [How migration works](#how-migration-works)
- [Prepare the nodes](#prepare-the-nodes)
- [Make sure a VM can move](#make-sure-a-vm-can-move)
- [Shared storage over NFS](#shared-storage-over-nfs)
- [Troubleshooting](#troubleshooting)

The commands use the variables from [node setup](node-setup.md#variables-used-in-the-commands),
plus `PEER`: the other node's address.

## How migration works

Migration is **peer-to-peer**: the source host's libvirtd, running as root, connects to the
target over SSH itself (`qemu+ssh://<target>/system` by default, or the node's `migrationURI`).
virtdock starts it and follows its progress, but doesn't relay the data.

- **Destination:**
  - Usually another virtdock node.
  - For hosts you don't want to register in virtdock, choose *Migrate to a host outside
    virtdock…* in the dialog and enter a libvirt URI such as `qemu+ssh://root@192.0.2.16/system`.
  - Allowed schemes are `qemu`, `qemu+ssh`, `qemu+libssh(2)`, `qemu+tls` and `qemu+tcp`.
  - URI parameters that make libvirtd run a program (`command`, `netcat`) are rejected.
- **Storage:** the dialog lists the VM's disks, where they are and whether they fit on the
  target, and preselects the mode that matches:
  - *Storage is on a shared location* (NFS, Ceph, iSCSI…): only memory is copied.
  - *Copy storage*: the disks are copied over the network. The destination needs a storage pool
    at the same path, and libvirt creates the disk files there.
  - *Copy changes only*: like *Copy storage*, but only the data above a base image that already
    exists on the destination is copied.

  Problems it can see beforehand, such as an ISO that only exists on the source or a full pool,
  are shown in the dialog.
- **Shut-off VMs:** with shared storage, only the definition moves. With *Copy storage*, virtdock
  starts the VM paused, migrates it with its disks and turns it off again on the destination: a
  move with disks, without running the guest. If it was set to start with the host, it still is
  on the destination.
- **Temporary migration:** untick both *keep defined on the destination* and *remove from the
  source*. The VM then runs on the destination until it shuts down.

A managed (non-P2P) mode, where virtdock coordinates both sides, is planned.

## Prepare the nodes

Do this on every node that VMs should move between, after the [node setup](node-setup.md).

The source node's libvirtd runs as root and connects to the target itself, so each node's root
needs an SSH key that the other nodes accept.

You don't need to allow root logins for this. Let root log in as the other node's `virtdock`
user, which is in the `libvirt` group:

```sh
# on every node: create root's key (once) and print it
sudo test -f /root/.ssh/id_ed25519 || sudo ssh-keygen -t ed25519 -N '' -f /root/.ssh/id_ed25519
sudo cat /root/.ssh/id_ed25519.pub
```

This is root's key in `/root/.ssh`, **not** virtdock's key from
[node setup, step 6](node-setup.md#6-give-virtdock-an-ssh-key) and not the `virtdock`
user's own: libvirtd runs as root, so that's the key it offers. Its comment is `root@<hostname>`.

Add each node's root key to `~virtdock/.ssh/authorized_keys` on the **other** nodes (append with
`tee -a`, as in [node setup, step 6](node-setup.md#install-the-public-key-on-the-node)), and
accept the host keys once from each side. Here one node connects to
the other directly; virtdock and your computer aren't involved:

```sh
# on each node, with PEER set to the other node's address (on hv1: PEER=hv2.lan, on hv2: PEER=hv1.lan)
PEER=hv2.lan
sudo virsh -c "qemu+ssh://virtdock@$PEER/system" list --all   # answer yes if the fingerprint matches
```

That's the same connection a migration makes, so a VM list (even an empty one) means this
direction works. Run it on both nodes: each direction needs its own key. If it asks for
`virtdock@...'s password`, the peer doesn't have this node's root key; compare
`sudo ssh-keygen -lf /root/.ssh/id_ed25519.pub` here with `sudo ssh-keygen -lf
~virtdock/.ssh/authorized_keys` on the peer.

Then tell virtdock to use that user for each node, in the node's settings or the config:

```yaml
nodes:
  - name: hv1
    uri: ssh://virtdock@hv1.lan
    migrationURI: qemu+ssh://virtdock@hv1.lan/system
  - name: hv2
    uri: ssh://virtdock@hv2.lan
    migrationURI: qemu+ssh://virtdock@hv2.lan/system
```

Also, on every node:

- **Firewall:** live migration sends the VM's memory directly between the QEMU processes on
  TCP ports **49152–49215**. Open them on every node that receives VMs:
  `sudo firewall-cmd --permanent --add-port=49152-49215/tcp && sudo firewall-cmd --reload`.
  Debian's and Fedora Server's default zone only allows SSH; Fedora Workstation's already allows
  1025–65535. `sudo firewall-cmd --list-all` shows what the zone of the node's interface allows.
- **Names:** the nodes must resolve each other's hostnames. If they don't (a host called
  `fedora` or `debian` usually doesn't), use addresses in `migrationURI`:
  `qemu+ssh://virtdock@192.168.1.12/system`.
- **Time:** keep the clocks in sync (`chrony` or `systemd-timesyncd`, on by default on Debian, Ubuntu and
  Fedora).

## Make sure a VM can move

A VM can move between two nodes when the target can run it as it is. Check these before relying
on migration between nodes from different years or distributions.

- **CPUs:** a running VM can only move to a node whose CPU offers everything the VM was started
  with. virtdock creates VMs with `host-passthrough` (the VM sees the host's exact CPU), which
  only migrates between **identical** CPUs. `host-model` is a bit more forgiving but still
  follows the source host. For nodes from different generations, give the VMs that should move a
  **named model** that every node supports: **Settings → General → CPU model → Named model**.
  The list shows which nodes can run each model and recommends the newest one all of them
  share; for example, an Ivy Bridge node (2012) and a Comet Lake node (2020) share
  `IvyBridge-IBRS`. On a running VM the change applies after the next shutdown and start. New
  VMs can get a named model in the create form.

  The VM loses CPU features newer than that model, which most workloads don't notice. Moving a
  **shut-off** VM has no CPU requirement: it starts fresh on the new CPU.
- **QEMU versions and machine types:** each VM is pinned to a machine type, such as
  `pc-q35-10.0`, which is the newest one of the QEMU on the node that created it. A newer QEMU
  runs older machine types, but not the other way round. So a VM created on a node with newer
  QEMU can't run on a node with older QEMU, **even when shut off**. Either create VMs that
  should move on the node with the oldest QEMU, or lower the VM's machine type under
  **Settings → Hardware → Machine → Change**. That list shows which nodes offer each machine
  type and recommends the newest one all of them have. On a running VM, the change applies after
  the next shutdown and start (fine for Linux guests; Windows may ask to re-activate).
- **Networks:** the VM's network must exist on the target under the **same name** (a libvirt
  network such as `lan`), or the same bridge must exist there (a VM attached directly to
  `br0`). Define the same libvirt networks on every node; see
  [The libvirt network](node-setup.md#the-libvirt-network) in the node setup.
- **Storage:** with shared storage (NFS, Ceph…), mount it at the same path on every node (see
  [Shared storage over NFS](#shared-storage-over-nfs)). Without it, use *Copy storage*; the
  target needs a pool at the same path
  ([node setup, step 4](node-setup.md#4-create-a-default-network-and-storage-pool) does that for
  `/var/lib/libvirt/images`).

virtdock checks all of these when you open the migrate dialog, under **Checks**: the CPU, the
machine type and firmware, the networks and bridges, the storage, security labels set by hand,
and placement rules. An error there means the migration will fail as chosen; the message says
what to change.

## Keep VMs apart (placement rules)

Some VMs back each other up: the members of a cluster, a primary database and its replica, two
DNS servers. On one node, they all go down with it. A **placement rule** (Settings → Placement
rules) keeps its VMs on different nodes:

- **Preferred:** a migration that puts two of them on one node gets a warning, but goes ahead.
  On a small cluster this still lets maintenance empty a node for a while.
- **Required:** virtdock refuses such a migration. The maintenance plugin then moves the VM to
  another node, or shuts it down if there is none.

The rules page shows where each VM is, and when a rule is broken right now (two of its VMs on
one node), which one to move. VMs are named in a rule; a VM keeps its name when it migrates.

## Shared storage over NFS

With the VM disks on an NFS share that every node mounts, a live migration only copies memory,
and a VM can be started on another node if its own node is down. The NAS then holds every disk
on it, so it becomes the one machine they all depend on.

The part that usually goes wrong is permissions. When a VM starts, libvirt checks the disk and
hands it to the QEMU user, and that user differs per distribution: `libvirt-qemu` (uid 64055) on
Debian and Ubuntu, `qemu` (uid 107) on Fedora. The NAS has never heard of either. So the share
must:

- let **root** on the nodes act as root (no root squash), so libvirt can change a disk's owner;
- use **NFSv3**, which sends plain user ids. With NFSv4 the NAS may refuse an owner it doesn't
  know, and the VM fails with `Cannot access storage file ... (as uid:64055, gid:64055):
  Permission denied`;
- let **any user** read and write, because the NAS's own permission rules can block the QEMU
  user even when the files look like `rwxrwxrwx`.

Restrict the export to the nodes' addresses: anyone root on a node is root on this share.

**1. Export the share from the NAS.**

<details>
<summary>Synology DSM</summary>

1. **Control Panel → Shared Folder → Create**. Untick **Enable Recycle Bin** (it would show up as
   a `#recycle` volume in the pool).
2. **Edit → NFS Permissions → Create**, once per node address: Privilege **Read/Write**, Squash
   **No mapping**, Security **sys**; tick *asynchronous*, *non-privileged ports* and *access
   mounted subfolders*. "Map root to admin" or "Map all users to admin" don't work: libvirt can
   then create a file but not set its owner (`Operation not permitted`).
3. Give **Everyone** read and write. In **File Station**: right-click the folder → **Properties
   → Permission → Create** → Everyone, Allow, Read & Write, for this folder, child folders and
   files; then tick *Apply to this folder, sub-folders and files*. Or over SSH on the NAS
   (Control Panel → Terminal & SNMP → Enable SSH service):

   ```sh
   sudo synoacltool -add /volume1/virtdock 'everyone:*:allow:rwxpdDaARWcCo:fd--'
   sudo synoacltool -get /volume1/virtdock     # should list an "everyone" line
   ```

</details>

<details>
<summary>A Linux NFS server</summary>

```sh
# /etc/exports, one line; then: sudo exportfs -ra
/srv/virtdock  192.168.1.11(rw,sync,no_root_squash,no_subtree_check) 192.168.1.12(rw,sync,no_root_squash,no_subtree_check)
```

```sh
sudo chmod 1777 /srv/virtdock
```

</details>

**2. Install the NFS client on every node.**

<details>
<summary>Debian / Ubuntu</summary>

```sh
sudo apt install nfs-common
```

</details>

<details>
<summary>Fedora</summary>

```sh
sudo dnf install nfs-utils
sudo setsebool -P virt_use_nfs 1     # lets SELinux allow QEMU to use disks on NFS
```

</details>

**3. Create the pool in virtdock**, on each node: **Storage → Create pool → Network file system
(NFS)**. Use the **same name and mount point** on every node (for example `nas` and `/mnt/nas`):
a VM's disk path, like `/mnt/nas/vm1.qcow2`, must exist on the node it moves to. Keep **NFS
version** at **NFSv3**.

**4. Check it on each node**, as the QEMU user (`libvirt-qemu` on Debian/Ubuntu, `qemu` on
Fedora):

```sh
QEMU_USER=libvirt-qemu     # qemu on Fedora
mount | grep /mnt/nas      # should say vers=3
sudo -u "$QEMU_USER" ls -ln /mnt/nas/ && echo LIST-OK
sudo -u "$QEMU_USER" touch /mnt/nas/qemu-test && echo WRITE-OK; sudo rm -f /mnt/nas/qemu-test
sudo touch /mnt/nas/x && sudo chown "$QEMU_USER" /mnt/nas/x && echo CHOWN-OK; sudo rm -f /mnt/nas/x
```

All three must print OK. In the migrate dialog virtdock then sees that the disks are on shared
storage and suggests *storage is on a shared location*.

**5. VMs on the share that start at boot.** Fedora runs one libvirt daemon per driver. The QEMU
daemon starts at boot and starts the VMs marked *Start automatically when the host boots* right
away, but the storage daemon, which mounts the share, only starts when something first talks to
it. So those VMs fail with `Failed to autostart VM ...: Cannot access storage file
'/mnt/nas/...'`, and libvirt doesn't try again.

**virtdock takes care of this, with no setup on the node.** It reads each node's libvirt log
(the SSH user needs to be in `systemd-journal`, see [Nodes](nodes.md)). When a VM fails to
autostart, the bell shows it, and virtdock starts the VM as soon as the storage pools it uses
are active, starting pools whose own autostart failed as well. The notification then says
*Started by virtdock at 13:03* and moves to *Dismissed recently*. virtdock does this only for
failures from the last 15 minutes (so only right after a boot), never for a VM that is running on
another node, and gives up after 15 minutes of waiting for storage or three failed starts,
leaving the notification open with the reason. To turn it off, set `autostartRetry: false` in
the config file, for all nodes or under one node.

*Optional:* if virtdock itself runs as a VM on that node, or the VMs must start without
virtdock, make the QEMU daemon wait at boot until every autostart pool is active (for at most
two minutes, so a dead NAS doesn't hold back VMs on local disks):

```sh
# on the node (Fedora)
sudo tee /usr/local/libexec/libvirt-wait-pools >/dev/null <<'EOF'
#!/bin/sh
# Runs before virtqemud at boot: waits until every autostart storage pool is
# active, so VMs that autostart find their disks on network pools (NFS...).
# virtstoraged tries a pool's autostart only once, so pools still down are
# started again every few seconds. After WAIT seconds it gives up and lets
# virtqemud start anyway, so a dead NAS doesn't hold back VMs on local disks.
# Once per boot: virtqemud exits when idle and starts again on demand, and a
# pool stopped on purpose later must stay stopped.
WAIT=${WAIT:-120}
MARK=${MARK:-/run/libvirt-wait-pools.done}
URI=storage:///system
[ -e "$MARK" ] && exit 0
end=$(($(date +%s) + WAIT))
while :; do
	if down=$(virsh -q -c "$URI" pool-list --inactive --autostart --name 2>&1); then
		down=$(printf '%s\n' "$down" | sed '/^$/d')
		[ -z "$down" ] && break
		printf '%s\n' "$down" | while IFS= read -r p; do
			virsh -q -c "$URI" pool-start "$p" >/dev/null 2>&1 && echo "started pool $p"
		done
	fi
	if [ "$(date +%s)" -ge "$end" ]; then
		echo "gave up after ${WAIT}s, not active: $(echo $down)" >&2
		break
	fi
	sleep 3
done
touch "$MARK"
EOF
sudo chmod 0755 /usr/local/libexec/libvirt-wait-pools
sudo mkdir -p /etc/systemd/system/virtqemud.service.d
sudo tee /etc/systemd/system/virtqemud.service.d/wait-pools.conf >/dev/null <<'EOF'
[Unit]
Wants=network-online.target
After=network-online.target

[Service]
ExecStartPre=-/usr/local/libexec/libvirt-wait-pools
TimeoutStartSec=180
EOF
sudo systemctl daemon-reload
sudo systemctl enable virtqemud.service   # start at boot, not only on demand
```

It takes effect at the next boot. To check it after a reboot, `journalctl -b -u virtqemud` should
show no `Failed to autostart`, and the VMs should be running. Debian and Ubuntu run a single
`libvirtd`, which starts the pools before the VMs and doesn't need this.

## Troubleshooting

| Symptom | Cause and fix |
| ------- | ------------- |
| The test in [Prepare the nodes](#prepare-the-nodes) asks for `virtdock@...'s password` | The peer doesn't accept this node's **root** key; the `virtdock` user's or virtdock's key doesn't count here. Compare fingerprints as described there. |
| Migration: `Network not found: no network with matching name 'lan'` | The target doesn't have the VM's libvirt network. Define it there with the same name ([node setup, step 8](node-setup.md#the-libvirt-network)). |
| Migration or start on another node: `Emulator ... does not support machine type 'pc-q35-…'` | The VM was created on a node with newer QEMU. Lower its machine type, or create it on the node with the oldest QEMU ([QEMU versions and machine types](#make-sure-a-vm-can-move)). |
| Live migration: `guest CPU doesn't match specification: missing features` or `the CPU is incompatible with host CPU` | The nodes have different CPUs and the VM uses `host-passthrough` or `host-model`. Give it a named CPU model both nodes support ([CPUs](#make-sure-a-vm-can-move)), or move it shut off. |
| `ls /mnt/nas` says `Permission denied` on one node only, and `mount \| grep /mnt/nas` shows nothing | The share isn't mounted there; you're looking at the empty local folder. Often a typo in the pool's mount point (`virsh -c qemu:///system pool-dumpxml nas \| grep path`). Remove the pool and create it again with the same mount point as on the other nodes. |
| VM won't start: `Cannot access storage file '/mnt/...' (as uid:64055, ...): Permission denied` | The disk is on NFS and the QEMU user can't read it. Check the share as in [Shared storage over NFS](#shared-storage-over-nfs) step 4: `ls` denied means the NAS's permissions block unknown users (give Everyone read/write); a failed `chown` means root squash or NFSv4 (use No mapping and NFSv3). |
| Migration from Debian/Ubuntu to Fedora/RHEL (or back), virtdock 0.0.11: `unsupported configuration: Security driver model 'apparmor' is not available` | The hosts confine VMs differently (AppArmor vs SELinux). From virtdock 0.0.12, migration leaves out the security labels the target doesn't support, and the target applies its own. Update virtdock. |
| UEFI VM between distributions, virtdock 0.0.11: `Failed to open file '/usr/share/OVMF/OVMF_VARS_4M.fd'` (or `/usr/share/edk2/ovmf/…`) | Debian and Fedora install the same UEFI firmware under different paths. From virtdock 0.0.12, a VM with automatic firmware (`<os firmware='efi'>`, what virtdock's create wizard makes) gets the target's own build. A VM with hand-picked firmware needs the same file at the same path on the target. |
| `unsupported configuration: Emulator '…' does not support machine type 'pc-q35-11.1'` | The VM was created on a host with a newer QEMU. The migrate dialog says so before you start. Set its machine type to the newest one the older host has (e.g. `pc-q35-10.0`) under Settings → Hardware → Machine → Change, then shut the VM down and start it again; or update QEMU on the older host. |
| VM marked *Start automatically when the host boots* stays off after a reboot, and `journalctl -b -u virtqemud` says `Failed to autostart VM ...: Cannot access storage file '/mnt/nas/...'` | Fedora: the share wasn't mounted yet when the VMs were started. virtdock starts them once the share is mounted (see [Shared storage over NFS](#shared-storage-over-nfs) step 5); check the bell for why it didn't. |
| Upload or new disk on NFS: `Failed to create file ...: Operation not permitted` | The NAS maps root to another user ("Map root to admin"), so libvirt can't set the file's owner. Use **No mapping**. |
