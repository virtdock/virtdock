# Setting up a new node

This guide takes a bare machine to a libvirt host that virtdock can manage. It covers Debian,
Ubuntu and Fedora. Other distributions work the same way, but their package names differ.

The steps:

1. [Check the hardware](#1-check-the-hardware)
2. [Install the OS](#2-install-the-os)
3. [Install libvirt and QEMU](#3-install-libvirt-and-qemu)
4. [Create a default network and storage pool](#4-create-a-default-network-and-storage-pool)
5. [Create the `virtdock` user](#5-create-the-virtdock-user)
6. [Give virtdock an SSH key](#6-give-virtdock-an-ssh-key)
7. [Optional: sudo for firewall and power](#7-optional-sudo-for-firewall-and-power)
8. [Optional: a bridge to the LAN](#8-optional-a-bridge-to-the-lan)
9. [Optional: migration between nodes](#9-optional-migration-between-nodes)
10. [Add the node in virtdock](#10-add-the-node-in-virtdock)

## Who's who

Up to four machines are involved, and each command in this guide says which one it runs on.

```
 your computer ──────── browser ───────▶ virtdock machine ───── SSH as `virtdock` ────▶ node
 (laptop: where you      (https)         (runs virtdock: a server,                       (the new libvirt host,
  run ssh, kubectl,                       a container or a pod)                           hv1.lan)
  and open the UI)                                                                          └─ guests (VMs)
```

| Name in this guide    | What it is | Example |
| --------------------- | ---------- | ------- |
| **node**              | The new machine you are installing: a hypervisor running libvirt and QEMU. The virtdock UI calls it a *host* under **Nodes**; "node" and "host" mean the same thing. | `hv1.lan` |
| **guest** / **VM**    | A virtual machine running on a node. Nothing in this guide runs inside a guest. | |
| **virtdock machine**  | Wherever virtdock itself runs: a Linux server with the `.deb` / `.rpm`, a Docker host, or a Kubernetes cluster (then it's a pod, with no shell you'd log in to). | `virtdock.lan` |
| **your computer**     | The machine you work from. You SSH to the node from here, and for Docker or Kubernetes you also create virtdock's SSH key here. It can be the same as the virtdock machine. | your laptop |

And the user accounts:

| Account                     | Lives on          | Used for |
| --------------------------- | ----------------- | -------- |
| your own account            | node              | Installing everything with `sudo`. |
| `virtdock`                  | node              | virtdock logs in to the node as this user (created in step 5). Member of `libvirt`, no password, SSH key only. |
| `virtdock` (service user)   | virtdock machine  | Only with the `.deb` / `.rpm`: the system user the service runs as. It holds the private key. Not the same account as the one on the node, even though the name is the same. |
| `root`                      | node              | Only for migration: libvirtd runs as root and connects to the other node itself (step 9). |

The key pair ties it together: the **private** key stays with virtdock (on the virtdock machine,
or in a Secret / mounted file), and the **public** key goes in `~virtdock/.ssh/authorized_keys` on
every node.

Code blocks start with `# on the node`, `# on the virtdock machine` or `# on your computer`.
[docs/nodes.md](nodes.md) lists everything virtdock expects from a node.

**If virtdock runs on the node itself** (the `.deb` / `.rpm` installed on the hypervisor), it
manages that host through the local libvirt socket (`uri: local`, the package default) and needs
no SSH. Do steps 1–4 and skip 5 and 6: the package already created a `virtdock` service user, so
`useradd` would fail. Make sure that user is in the `libvirt` group
(`sudo usermod -aG libvirt virtdock`, then `sudo systemctl restart virtdock`).

## 1. Check the hardware

- Turn on **Intel VT-x** or **AMD-V (SVM)** in the BIOS / UEFI setup. Without it, VMs run with
  software emulation and are very slow.
- For PCI passthrough, also turn on **VT-d** (Intel) or **AMD-Vi / IOMMU** (AMD).
- Give the VM images their own disk or a large partition if you can.

You can check the CPU from any Linux live USB:

```sh
# on the node (or a live USB booted on it)
grep -Ec '(vmx|svm)' /proc/cpuinfo    # more than 0 means the CPU supports it
```

## 2. Install the OS

Use a server or minimal install: a node doesn't need a desktop.

| Distribution  | Image                                                  | Notes |
| ------------- | ------------------------------------------------------ | ----- |
| Debian 12/13  | `debian-*-amd64-netinst.iso` from debian.org           | In *Software selection*, untick the desktop and tick **SSH server** and **standard system utilities**. |
| Ubuntu 24.04  | *Ubuntu Server* ISO from ubuntu.com                    | Tick **Install OpenSSH server**. You can import your SSH key from GitHub here. |
| Fedora 41+    | *Fedora Server* ISO from fedoraproject.org             | SSH is on by default. Fedora Server gives `/` only 15 GB of LVM; grow it, or add a volume for `/var/lib/libvirt`. |

During the install:

- **Hostname:** pick a stable name (`hv1`), and make sure other machines can resolve it (DNS or
  a DHCP reservation on your router). Migration and the console links use it.
- **Network:** a fixed address (static IP or DHCP reservation) makes life easier.
- **Disk:** VM images go to `/var/lib/libvirt/images` by default, so that is where the space
  should be. With separate partitions, give `/var` (or `/var/lib/libvirt`) most of the disk.
- **Your own account:** create an admin account for yourself. On Debian, if you set a root
  password, the installer does not add your account to `sudo`; do that afterwards with
  `su -` and `usermod -aG sudo <you>`.

After the first boot, update and reboot:

```sh
# on the node, Debian / Ubuntu
sudo apt update && sudo apt full-upgrade -y && sudo reboot

# on the node, Fedora
sudo dnf upgrade -y && sudo reboot
```

## 3. Install libvirt and QEMU

### Debian and Ubuntu

```sh
# on the node
sudo apt install -y --no-install-recommends \
  qemu-system-x86 qemu-utils libvirt-daemon-system libvirt-clients \
  ovmf swtpm swtpm-tools virtiofsd dnsmasq-base netcat-openbsd
sudo systemctl enable --now libvirtd
```

### Fedora

```sh
# on the node
sudo dnf install -y @virtualization edk2-ovmf swtpm swtpm-tools virtiofsd nmap-ncat
# Fedora uses one daemon per driver, started on demand through their sockets:
for drv in qemu network nodedev nwfilter secret storage interface proxy; do
  sudo systemctl enable --now virt${drv}d.socket virt${drv}d-ro.socket virt${drv}d-admin.socket
done
```

### What the packages are for

| Package                          | Why |
| -------------------------------- | --- |
| QEMU, libvirt daemon             | Run the VMs |
| `libvirt-clients` / `libvirt-client` | `virsh`, used by virtdock for the serial console |
| `ovmf` / `edk2-ovmf`             | UEFI and Secure Boot for VMs |
| `swtpm`, `swtpm-tools`           | TPM for VMs (Windows 11) |
| `virtiofsd`                      | Shared folders between host and VM |
| `netcat-openbsd` / `nmap-ncat`   | Fallback to reach libvirt over SSH when socket forwarding is blocked |

On ARM64 hosts, use `qemu-system-arm` and `qemu-efi-aarch64` (Debian / Ubuntu) or
`edk2-aarch64` (Fedora) instead of the x86 packages.

### Check it

```sh
# on the node
sudo virt-host-validate qemu          # every line should say PASS (IOMMU may WARN; see below)
sudo virsh -c qemu:///system version  # shows the libvirt and QEMU versions
```

If `/dev/kvm` is missing, virtualization is off in the BIOS (step 1).

**PCI passthrough** (optional) also needs the IOMMU turned on in the kernel. On Intel CPUs, add
`intel_iommu=on iommu=pt` to the kernel command line (AMD turns it on by default):

```sh
# on the node, Debian / Ubuntu: add the options to GRUB_CMDLINE_LINUX_DEFAULT in /etc/default/grub, then
sudo update-grub && sudo reboot
# on the node, Fedora
sudo grubby --update-kernel=ALL --args="intel_iommu=on iommu=pt" && sudo reboot
```

## 4. Create a default network and storage pool

A fresh libvirt has a NAT network called `default` (192.168.122.0/24), but it may not start at
boot, and it has no storage pool until something creates one.

```sh
# on the node
sudo virsh net-autostart default
sudo virsh net-start default            # "already active" is fine

sudo virsh pool-define-as default dir --target /var/lib/libvirt/images
sudo virsh pool-build default
sudo virsh pool-start default
sudo virsh pool-autostart default
```

You can also do this later in virtdock (**Storage** and **Networks** on the host), but the create
VM wizard needs at least one pool and one network.

Keep pools for VM images only. Everyone with the operator role can use every volume in every
pool, so don't point a pool at `/`, `/home` or the host's own LVM volume group.

On Fedora, SELinux only lets QEMU use files labelled for virtualization. Pools under
`/var/lib/libvirt/images` are labelled already. For a pool elsewhere (e.g. `/srv/vms`):

```sh
# on the node, Fedora
sudo semanage fcontext -a -t virt_image_t '/srv/vms(/.*)?'
sudo restorecon -R /srv/vms
```

## 5. Create the `virtdock` user

virtdock logs in to the node over SSH as an ordinary user. Use a dedicated user for it, not root
and not your own account: admins in virtdock get a terminal as this user, so it should have
access to libvirt and nothing else.

```sh
# on the node
sudo useradd --create-home --shell /bin/bash \
  --groups libvirt,systemd-journal virtdock
```

- **`libvirt`** gives access to the system libvirt (`qemu:///system`) without root.
- **`systemd-journal`** lets the **Logs** tab read system logs. Leave it out if you don't want
  that.
- Don't set a password. The user can then only log in with an SSH key.

Add your own account to `libvirt` too, so you can use `virsh` without sudo:

```sh
# on the node
sudo usermod -aG libvirt "$USER"      # log out and in again for it to take effect
```

Check that the user can reach libvirt:

```sh
# on the node
sudo -u virtdock virsh -c qemu:///system list --all
```

An empty list (no error) is what you want.

## 6. Give virtdock an SSH key

virtdock logs in to the node with an SSH key: the **private** key stays with virtdock, and the
**public** key goes on the node. You make one key pair and reuse it for every node.

### Create the key pair (once, not per node)

Where you create it depends on how virtdock runs:

| How virtdock runs          | Create the key on   | Private key ends up in |
| -------------------------- | ------------------- | ---------------------- |
| `.deb` / `.rpm` package    | the virtdock machine | `/var/lib/virtdock/.ssh/id_ed25519`, owned by the `virtdock` service user |
| Docker Compose             | your computer (the Docker host) | `deploy/compose/ssh/id_ed25519` (see [its README](../deploy/compose/ssh/README.md)) |
| Kubernetes                 | your computer        | a Secret, mounted in the pod; see the [chart README](../charts/virtdock/README.md) |
| `make dev` / by hand       | your computer        | your own `~/.ssh/id_ed25519`, or `ssh.identityFiles` in the config |

Package install:

```sh
# on the virtdock machine
sudo -u virtdock mkdir -p -m 700 /var/lib/virtdock/.ssh
sudo -u virtdock ssh-keygen -t ed25519 -N '' -C virtdock@$(hostname) \
  -f /var/lib/virtdock/.ssh/id_ed25519
sudo cat /var/lib/virtdock/.ssh/id_ed25519.pub
```

Docker Compose:

```sh
# on your computer, in the virtdock checkout
ssh-keygen -t ed25519 -N '' -C virtdock -f deploy/compose/ssh/id_ed25519
sudo chown 65532 deploy/compose/ssh/id_ed25519    # Linux only: the container's user
cat deploy/compose/ssh/id_ed25519.pub
```

Kubernetes:

```sh
# on your computer, in a folder you keep private
mkdir -p virtdock-ssh && cd virtdock-ssh
ssh-keygen -t ed25519 -N '' -C virtdock -f virtdock_ed25519
cat virtdock_ed25519.pub
```

The key has no passphrase because virtdock runs unattended. Protect the file instead; anyone who
has it can log in to your nodes as `virtdock`.

### Install the public key on the node

Copy the `.pub` line you just printed. The node's `virtdock` user has no password, so
`ssh-copy-id` can't log in as it; install the key with your own account instead:

```sh
# on the node: paste the .pub line in place of ssh-ed25519 AAAA...
sudo install -d -m 700 -o virtdock -g virtdock ~virtdock/.ssh
echo 'ssh-ed25519 AAAA... virtdock' | sudo tee -a ~virtdock/.ssh/authorized_keys
sudo chown virtdock:virtdock ~virtdock/.ssh/authorized_keys
sudo chmod 600 ~virtdock/.ssh/authorized_keys
```

To accept the key only from the virtdock machine, start the line with its address:
`from="192.168.1.10" ssh-ed25519 AAAA...`. Don't add `command=` or `no-pty`: virtdock needs a
shell for logs, the terminal and the serial console.

### Test the key and trust the node's host key

Test from wherever the **private** key is, never from the node itself (the node doesn't have
the private key, so ssh would fall back to a password, which the `virtdock` user doesn't have).
Use the node's name or address **as the virtdock machine sees it**. A `Host` alias from your own
`~/.ssh/config` doesn't exist inside a container or pod; `ssh -G <alias> | grep -E '^(hostname|port) '`
shows what an alias points to.

An empty VM list means it works:

```
 Id   Name   State
--------------------
```

virtdock also checks the node's SSH **host key** and refuses unknown hosts, unless
`ssh.acceptNewHostKeys: true` is set (trust on first use). How to record it ahead of time:

Package install: log in once as the service user and answer `yes`, which saves the host key
where virtdock reads it:

```sh
# on the virtdock machine
sudo -u virtdock ssh -i /var/lib/virtdock/.ssh/id_ed25519 virtdock@hv1.lan virsh -c qemu:///system list --all
```

Docker Compose and Kubernetes: test with the key file, then collect the host key into a
`known_hosts` file next to it:

```sh
# on your computer, next to the private key
ssh -i ./virtdock_ed25519 virtdock@hv1.lan virsh -c qemu:///system list --all
ssh-keyscan hv1.lan >> known_hosts            # add -p <port> if SSH isn't on 22
ssh-keygen -lf known_hosts                     # compare with the fingerprint ssh showed you
```

For Compose, that file is `deploy/compose/ssh/known_hosts`. For Kubernetes, put both files in the
Secret, and restart the pod if you created the Secret yourself:

```sh
# on your computer
kubectl -n virtdock create secret generic virtdock-ssh \
  --from-file=id_ed25519=virtdock_ed25519 --from-file=known_hosts=known_hosts \
  --dry-run=client -o yaml | kubectl apply -f -
kubectl -n virtdock rollout restart deploy/virtdock
```

On the node, `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` prints the fingerprint to compare
against.

## 7. Optional: sudo for firewall and power

Without this, the **Firewall** tab is read-only or empty and **Restart / Shut down** are refused.
virtdock never asks for a sudo password; it only uses rules that need none. Allow exactly the
commands you want:

```sh
# on the node
sudo visudo -f /etc/sudoers.d/virtdock
```

```
virtdock ALL=(root) NOPASSWD: /usr/bin/firewall-cmd, /usr/bin/systemctl reboot, /usr/bin/systemctl poweroff
```

The Firewall tab needs `firewalld`. Fedora has it already; on Debian and Ubuntu, install it if you
want the tab (and turn off `ufw` on Ubuntu if you used it, so they don't fight):

```sh
# on the node, Debian / Ubuntu
sudo apt install -y firewalld
sudo systemctl enable --now firewalld
sudo firewall-cmd --permanent --add-service=ssh && sudo firewall-cmd --reload
```

## 8. Optional: a bridge to the LAN

The `default` network puts VMs behind NAT: they reach the internet, but the LAN can't reach
them. To give VMs addresses on your LAN, bridge the node's network card. The node's IP address
moves from the card to the bridge, so your SSH session drops when you apply it.

First find the card's name and what manages the network:

```sh
# on the node
ip -br link                                 # the card: enp1s0, eno1, ...
command -v nmcli netplan                    # which of the two is installed, if any
```

| You have                         | Usually on                          | Use |
| -------------------------------- | ----------------------------------- | --- |
| `nmcli`                          | Fedora, desktop installs            | [NetworkManager](#networkmanager-fedora) |
| `netplan`                        | Ubuntu Server                       | [netplan](#netplan-ubuntu-server) |
| neither (`/etc/network/interfaces`) | Debian server installs           | [ifupdown](#ifupdown-debian) |

Replace `enp1s0` below with your card. Working over SSH, set up an automatic rollback first, so a
mistake doesn't lock you out. This undoes the change after 5 minutes unless you cancel it
(shown for ifupdown; for the others, restore their config file the same way):

```sh
# on the node
sudo cp /etc/network/interfaces /etc/network/interfaces.bak
sudo systemd-run --on-active=5min --unit=br0-revert sh -c \
  'cp /etc/network/interfaces.bak /etc/network/interfaces; ip link del br0; systemctl restart networking'
```

After applying, reconnect, check that `ip -br addr show br0` has the address, and cancel the
rollback with `sudo systemctl stop br0-revert.timer`. With DHCP the bridge normally takes the
card's MAC address, so the lease stays the same.

### NetworkManager (Fedora)

```sh
# on the node
sudo nmcli con add type bridge ifname br0 con-name br0 stp no
sudo nmcli con add type bridge-slave ifname enp1s0 master br0
sudo nmcli con down "$(nmcli -g GENERAL.CONNECTION dev show enp1s0)"
sudo nmcli con up br0
```

### netplan (Ubuntu Server)

Put this in `/etc/netplan/01-br0.yaml` and remove `enp1s0` from the existing file in
`/etc/netplan/`, then run `sudo netplan try` (it rolls back by itself unless you confirm):

```yaml
network:
  version: 2
  ethernets:
    enp1s0: { dhcp4: false }
  bridges:
    br0:
      interfaces: [enp1s0]
      dhcp4: true
```

### ifupdown (Debian)

```sh
# on the node
sudo apt install -y bridge-utils
```

In `/etc/network/interfaces`, **replace** the card's existing lines (usually
`allow-hotplug enp1s0` and `iface enp1s0 inet dhcp`) with:

```
auto enp1s0
iface enp1s0 inet manual

auto br0
iface br0 inet dhcp
    bridge_ports enp1s0
    bridge_stp off
    bridge_fd 0
```

For a static address, write `iface br0 inet static` and move the card's `address` and `gateway`
lines under `br0`. Apply with:

```sh
# on the node
sudo systemctl restart networking
```

### The libvirt network

Then define a libvirt network on top of the bridge. Operators can only attach VMs to libvirt
networks, so this is what makes the bridge usable for them:

```sh
# on the node
cat > /tmp/lan.xml <<'EOF'
<network>
  <name>lan</name>
  <forward mode="bridge"/>
  <bridge name="br0"/>
</network>
EOF
sudo virsh net-define /tmp/lan.xml
sudo virsh net-start lan
sudo virsh net-autostart lan
```

## 9. Optional: migration between nodes

Migration is peer-to-peer: the **source** host's libvirtd, running as root, connects to the
**target** host over SSH itself. virtdock doesn't relay it. So each node's root needs an SSH key
that the other nodes accept.

You don't need to allow root logins for this. Let root log in as the other node's `virtdock`
user, which is in the `libvirt` group:

```sh
# on every node: create root's key (once) and print it
sudo test -f /root/.ssh/id_ed25519 || sudo ssh-keygen -t ed25519 -N '' -f /root/.ssh/id_ed25519
sudo cat /root/.ssh/id_ed25519.pub
```

Add each node's root key to `~virtdock/.ssh/authorized_keys` on the **other** nodes (as in
step 6), and accept the host keys once from each side. Here one node connects to the other
directly; virtdock and your computer aren't involved:

```sh
# on the node hv1
sudo ssh virtdock@hv2.lan true
# on the node hv2
sudo ssh virtdock@hv1.lan true
```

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

Also:

- **Firewall:** live migration sends the VM's memory directly between the QEMU processes on
  TCP ports **49152–49215**. Open them between the nodes:
  `sudo firewall-cmd --permanent --add-port=49152-49215/tcp && sudo firewall-cmd --reload`.
- **Names:** the nodes must resolve each other's hostnames.
- **CPUs:** live migration between different CPU generations needs a CPU model both support. The
  default `host-model` usually works between similar machines; use a named model (e.g.
  `x86-64-v3`) for mixed hardware.
- **Storage:** with shared storage (NFS, Ceph…), mount it at the same path on every node. Without
  it, use *Copy storage*; the target needs a pool at the same path (step 4 does that for
  `/var/lib/libvirt/images`).
- **Time:** keep the clocks in sync (`chrony` or `systemd-timesyncd`, on by default on all three).

## 10. Add the node in virtdock

In the virtdock UI (in the browser on your computer), go to **Nodes → Add node** and enter `ssh://virtdock@hv1.lan` (add `:2222` for
another SSH port). Or add it to the config:

```yaml
nodes:
  - name: hv1
    uri: ssh://virtdock@hv1.lan
```

The node turns green within a few seconds. If it doesn't, its error is shown on the node and in
virtdock's log: `journalctl -u virtdock` on the virtdock machine for the package,
`docker compose logs virtdock` for Compose, `kubectl -n virtdock logs deploy/virtdock` for Kubernetes.

## Troubleshooting

| Symptom | Cause and fix |
| ------- | ------------- |
| `unknown host key for hv1.lan:22` | The node's host key isn't trusted yet. Record it as in step 6, or set `ssh.acceptNewHostKeys: true`. |
| `host key for hv1.lan:22 CHANGED (possible MITM)` | If you didn't just reinstall the node, find out why before going on. If you did, it has a new host key: remove the old line from virtdock's `known_hosts` (`ssh-keygen -R hv1.lan -f <file>`) and accept the new one. |
| `ssh` asks for `virtdock@hv1.lan's password` | The private key wasn't used: you ran the test on the node instead of where the private key is, or the key file doesn't exist (`Identity file ... not accessible`). The `virtdock` user has no password, so a password never works. |
| `unable to authenticate` (in virtdock) | The public key isn't in `~virtdock/.ssh/authorized_keys`, or the file or `.ssh` is writable by others (sshd then ignores it). Check `sudo journalctl -u ssh -n 20` (`sshd` on Fedora) on the node. |
| `authentication unavailable` / `Permission denied` from libvirt | The user isn't in the `libvirt` group, or was added after it last logged in. Check with `id virtdock`. |
| A message that socket forwarding was refused, once per node | Normal on Fedora (SELinux). virtdock uses `virt-ssh-helper` or `nc` instead; nothing to do. |
| Firewall tab: "Authorization failed" | Add the sudoers rule from step 7. |
| No UEFI / Secure Boot / TPM in the create VM wizard | `ovmf` / `edk2-ovmf` or `swtpm` is missing (step 3). Reconnect the node after installing. |
| VMs are very slow, `virt-host-validate` fails on `/dev/kvm` | Virtualization is off in the BIOS (step 1). |
| Fedora: VM won't start, "Permission denied" on its disk | SELinux label; see step 4. |
| `nmcli: command not found` | The node doesn't use NetworkManager (normal on Debian servers). Use the ifupdown variant in step 8. |
