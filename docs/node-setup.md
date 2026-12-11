# Setting up a new node

This guide takes a bare machine to a libvirt host that virtdock can manage. It covers Debian,
Ubuntu and Fedora. Other distributions work the same way, but their package names differ.

The steps (the commands use a few [variables](#variables-used-in-the-commands) you set once):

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

Most steps are the same on every distribution. Where they differ (steps 2, 3, 4, 7 and 8), the
commands are in collapsed blocks labelled **Debian / Ubuntu** or **Fedora**: open the one for your
node and skip the others.

**If virtdock runs on the node itself** (the `.deb` / `.rpm` installed on the hypervisor), it
manages that host through the local libvirt socket (`uri: local`, the package default) and needs
no SSH. Do steps 1–4 and skip 5 and 6: the package already created a `virtdock` service user, so
`useradd` would fail. Make sure that user is in the `libvirt` group
(`sudo usermod -aG libvirt virtdock`, then `sudo systemctl restart virtdock`).

## Variables used in the commands

The commands use a few shell variables, so you type a name once instead of editing every line.
Set them in the shell where you run the commands. They're gone when you close the terminal, so
set them again in a new one, and on each machine: a variable set on your computer doesn't exist
on the node.

| Variable    | Set on                        | What it is | Example |
| ----------- | ----------------------------- | ---------- | ------- |
| `NODE`      | the virtdock machine / your computer | The node's name or address **as the virtdock machine reaches it** | `hv1.lan` |
| `NODE_PORT` | the virtdock machine / your computer | The node's SSH port, as the virtdock machine reaches it | `22` |
| `KEY`       | the virtdock machine / your computer | virtdock's private key file (step 6 sets it) | `~/.ssh/id_ed25519` |
| `NIC`       | the node                      | The network card to bridge (step 8) | `enp1s0` |
| `MAC`       | the node                      | That card's MAC address; step 8 reads it from the card | |
| `PEER`      | the node                      | The other node, for migration (step 9) | `hv2.lan` |

```sh
# on the virtdock machine / your computer
NODE=hv1.lan
NODE_PORT=22
```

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
- **Network:** give the node a fixed address: a static IP, or a DHCP reservation for its card's
  MAC address on your router. virtdock, migration and any port forwards rely on it staying put.
- **Disk:** VM images go to `/var/lib/libvirt/images` by default, so that is where the space
  should be. With separate partitions, give `/var` (or `/var/lib/libvirt`) most of the disk.
- **Your own account:** create an admin account for yourself. On Debian, if you set a root
  password, the installer does not add your account to `sudo`; do that afterwards with
  `su -` and `usermod -aG sudo <you>`.

After the first boot, update and reboot:

<details>
<summary><b>Debian / Ubuntu</b></summary>

```sh
# on the node
sudo apt update && sudo apt full-upgrade -y && sudo reboot
```

</details>

<details>
<summary><b>Fedora</b></summary>

```sh
# on the node
sudo dnf upgrade -y && sudo reboot
```

</details>

## 3. Install libvirt and QEMU

<details>
<summary><b>Debian / Ubuntu</b></summary>

```sh
# on the node
sudo apt install -y --no-install-recommends \
  qemu-system-x86 qemu-utils libvirt-daemon-system libvirt-clients \
  ovmf swtpm swtpm-tools virtiofsd dnsmasq-base netcat-openbsd
sudo systemctl enable --now libvirtd
```

On ARM64 hosts, use `qemu-system-arm` and `qemu-efi-aarch64` instead of `qemu-system-x86` and
`ovmf`.

</details>

<details>
<summary><b>Fedora</b></summary>

```sh
# on the node
sudo dnf install -y @virtualization edk2-ovmf swtpm swtpm-tools virtiofsd nmap-ncat
# Fedora uses one daemon per driver, started on demand through their sockets:
for drv in qemu network nodedev nwfilter secret storage interface proxy; do
  sudo systemctl enable --now virt${drv}d.socket virt${drv}d-ro.socket virt${drv}d-admin.socket
done
```

On ARM64 hosts, use `edk2-aarch64` instead of `edk2-ovmf`.

</details>

### What the packages are for

| Package                          | Why |
| -------------------------------- | --- |
| QEMU, libvirt daemon             | Run the VMs |
| `libvirt-clients` / `libvirt-client` | `virsh`, used by virtdock for the serial console |
| `ovmf` / `edk2-ovmf`             | UEFI and Secure Boot for VMs |
| `swtpm`, `swtpm-tools`           | TPM for VMs (Windows 11) |
| `virtiofsd`                      | Shared folders between host and VM |
| `netcat-openbsd` / `nmap-ncat`   | Fallback to reach libvirt over SSH when socket forwarding is blocked |

### Check it

```sh
# on the node
sudo virt-host-validate qemu          # every line should say PASS (IOMMU may WARN; see below)
sudo virsh -c qemu:///system version  # shows the libvirt and QEMU versions
```

If `/dev/kvm` is missing, virtualization is off in the BIOS (step 1).

**PCI passthrough** (optional) also needs the IOMMU turned on in the kernel. On Intel CPUs, add
`intel_iommu=on iommu=pt` to the kernel command line (AMD turns it on by default):

<details>
<summary><b>Debian / Ubuntu</b></summary>

Add the options to `GRUB_CMDLINE_LINUX_DEFAULT` in `/etc/default/grub`, then:

```sh
# on the node
sudo update-grub && sudo reboot
```

</details>

<details>
<summary><b>Fedora</b></summary>

```sh
# on the node
sudo grubby --update-kernel=ALL --args="intel_iommu=on iommu=pt" && sudo reboot
```

</details>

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

<details>
<summary><b>Fedora</b>: pools outside <code>/var/lib/libvirt/images</code> (SELinux)</summary>

SELinux only lets QEMU use files labelled for virtualization. Pools under
`/var/lib/libvirt/images` are labelled already. For a pool elsewhere (e.g. `/srv/vms`):

```sh
# on the node
sudo semanage fcontext -a -t virt_image_t '/srv/vms(/.*)?'
sudo restorecon -R /srv/vms
```

</details>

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

### Adding a node to a virtdock that already manages others?

Then the key pair already exists: don't create a new one, or virtdock (which has the old private
key) still can't log in. Take the public key from a node virtdock already manages. Each line in
`authorized_keys` ends with a comment naming where the key was made (`virtdock@talos`,
`virtdock@<hostname>`…), and `ssh-keygen -lf` lists them:

```sh
# on a node virtdock already manages
sudo ssh-keygen -lf ~virtdock/.ssh/authorized_keys   # find virtdock's line by its comment
sudo cat ~virtdock/.ssh/authorized_keys              # copy that line
```

Then skip to [Install the public key on the node](#install-the-public-key-on-the-node).

### Create the key pair (once, not per node)

Where the key lives depends on how virtdock runs. **Open only the block that matches your setup**;
each one ends by setting `KEY`, which the rest of this step uses.

| How virtdock runs          | Create the key on   | Private key ends up in |
| -------------------------- | ------------------- | ---------------------- |
| `.deb` / `.rpm` package    | the virtdock machine | `/var/lib/virtdock/.ssh/id_ed25519`, owned by the `virtdock` service user |
| Docker Compose             | your computer (the Docker host) | `deploy/compose/ssh/id_ed25519` (see [its README](../deploy/compose/ssh/README.md)) |
| Kubernetes                 | your computer        | a Secret, mounted in the pod; see the [chart README](../charts/virtdock/README.md) |
| `make dev` / by hand       | your computer        | your own `~/.ssh/id_ed25519`, or `ssh.identityFiles` in the config |

Never run these on the node: the node only ever gets the **public** key.

<details>
<summary><b>Package install</b> (<code>.deb</code> / <code>.rpm</code>)</summary>

The package created `/var/lib/virtdock` and its service user. If `/var/lib/virtdock` doesn't
exist, the package isn't installed on this machine: you're on the wrong machine, or you run
virtdock another way.

```sh
# on the virtdock machine
KEY=/var/lib/virtdock/.ssh/id_ed25519
sudo -u virtdock mkdir -p -m 700 /var/lib/virtdock/.ssh
sudo -u virtdock test -f "$KEY" || \
  sudo -u virtdock ssh-keygen -t ed25519 -N '' -C "virtdock@$(hostname)" -f "$KEY"
sudo cat "$KEY.pub"
```

</details>

<details>
<summary><b>Docker Compose</b></summary>

```sh
# on your computer, in the virtdock checkout
KEY=deploy/compose/ssh/id_ed25519
test -f "$KEY" || ssh-keygen -t ed25519 -N '' -C virtdock -f "$KEY"
sudo chown 65532 "$KEY"    # Linux only: the container's user
cat "$KEY.pub"
```

</details>

<details>
<summary><b>Kubernetes</b></summary>

```sh
# on your computer, in a folder you keep private
mkdir -p virtdock-ssh && cd virtdock-ssh
KEY=$PWD/virtdock_ed25519
test -f "$KEY" || ssh-keygen -t ed25519 -N '' -C virtdock -f "$KEY"
cat "$KEY.pub"
```

</details>

<details>
<summary><b><code>make dev</code> / by hand</b></summary>

virtdock uses your own SSH key, so there's nothing to create if you already have one:

```sh
# on your computer
KEY=~/.ssh/id_ed25519
test -f "$KEY" || ssh-keygen -t ed25519 -f "$KEY"
cat "$KEY.pub"
```

</details>

The key has no passphrase because virtdock runs unattended. Protect the file instead; anyone who
has it can log in to your nodes as `virtdock`.

### Install the public key on the node

Copy the `.pub` line you just printed. The node's `virtdock` user has no password, so
`ssh-copy-id` can't log in as it; install the key with your own account instead:

```sh
# on the node: paste the .pub line in place of ssh-ed25519 AAAA...
PUBKEY='ssh-ed25519 AAAA... virtdock'
sudo install -d -m 700 -o virtdock -g virtdock ~virtdock/.ssh
echo "$PUBKEY" | sudo tee -a ~virtdock/.ssh/authorized_keys
sudo chown virtdock:virtdock ~virtdock/.ssh/authorized_keys
sudo chmod 600 ~virtdock/.ssh/authorized_keys
sudo ssh-keygen -lf ~virtdock/.ssh/authorized_keys     # every key the node accepts, one per line
```

Always add keys with `tee -a` (append), as above, rather than in an editor: the file often holds
several keys (virtdock's, other nodes' root keys for migration, maybe your own), and overwriting
one locks that machine out without any error. The last command lists them all; check that none
went missing.

To accept the key only from the virtdock machine, start the line with its address:
`from="192.168.1.10" ssh-ed25519 AAAA...`. Don't add `command=` or `no-pty`: virtdock needs a
shell for logs, the terminal and the serial console.

### Test the key and trust the node's host key

Test from wherever the **private** key is, never from the node itself (the node doesn't have
the private key, so ssh would fall back to a password, which the `virtdock` user doesn't have).
`NODE` must be the node's name or address **as the virtdock machine sees it**. A `Host` alias from
your own `~/.ssh/config` doesn't exist inside a container or pod; `ssh -G <alias> | grep -E
'^(hostname|port) '` shows what an alias points to.

First compare fingerprints, so you know you're trusting the right machine:

```sh
# on the node
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
```

virtdock checks the node's SSH **host key** and refuses unknown hosts, unless
`ssh.acceptNewHostKeys: true` is set (trust on first use). Test the key and record the host key
where your setup reads it. An empty VM list means it works:

```
 Id   Name   State
--------------------
```

<details>
<summary><b>Package install</b></summary>

Log in once as the service user and answer `yes` if the fingerprint matches. That saves the host
key where virtdock reads it:

```sh
# on the virtdock machine
sudo -u virtdock ssh -i "$KEY" -p "$NODE_PORT" "virtdock@$NODE" virsh -c qemu:///system list --all
```

</details>

<details>
<summary><b>Docker Compose</b> / <b>Kubernetes</b></summary>

Test with the key file, then collect the host key into a `known_hosts` file next to it:

```sh
# on your computer, next to the private key
ssh -i "$KEY" -p "$NODE_PORT" "virtdock@$NODE" virsh -c qemu:///system list --all
ssh-keyscan -p "$NODE_PORT" "$NODE" >> "$(dirname "$KEY")/known_hosts"
ssh-keygen -lf "$(dirname "$KEY")/known_hosts"     # compare with the node's fingerprint
```

For Compose, that's `deploy/compose/ssh/known_hosts`, which is what the container reads.

For Kubernetes, the **first** time, put both files in the Secret:

```sh
# on your computer, in the virtdock-ssh folder
kubectl -n virtdock create secret generic virtdock-ssh \
  --from-file=id_ed25519=virtdock_ed25519 --from-file=known_hosts=known_hosts
```

For **every node after that**, add only its host keys to the Secret's `known_hosts`. This keeps
the private key and the other nodes' entries as they are, and you don't need the private key on
your computer:

```sh
# on your computer, with kubectl pointing at the cluster (NODE and NODE_PORT set as before)
kubectl -n virtdock get secret virtdock-ssh -o jsonpath='{.data.known_hosts}' | base64 -d > known_hosts
ssh-keyscan -p "$NODE_PORT" "$NODE" 2>/dev/null >> known_hosts
ssh-keygen -lf known_hosts            # the old nodes plus the new one; compare its fingerprints
kubectl -n virtdock patch secret virtdock-ssh --type merge \
  -p "{\"data\":{\"known_hosts\":\"$(base64 < known_hosts | tr -d '\n')\"}}"
```

No restart is needed: the Secret is mounted as a folder, so Kubernetes updates the file in the
running pod within about a minute, and virtdock reads `known_hosts` on every connection attempt.
A node showing `unknown host key` turns green at its next retry. If you installed with the chart's
`ssh.knownHosts` value instead of your own Secret, add the lines there and run `helm upgrade`.

</details>

<details>
<summary><b><code>make dev</code> / by hand</b></summary>

`ssh` saves the host key in your own `~/.ssh/known_hosts`, which virtdock reads:

```sh
# on your computer
ssh -i "$KEY" -p "$NODE_PORT" "virtdock@$NODE" virsh -c qemu:///system list --all
```

</details>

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

The Firewall tab needs `firewalld`. Fedora has it already.

<details>
<summary><b>Debian / Ubuntu</b>: install firewalld</summary>

Install it if you want the tab (and turn off `ufw` on Ubuntu if you used it, so they don't
fight):

```sh
# on the node
sudo apt install -y firewalld
sudo systemctl enable --now firewalld
sudo firewall-cmd --permanent --add-service=ssh && sudo firewall-cmd --reload
```

</details>

## 8. Optional: a bridge to the LAN

The `default` network puts VMs behind NAT: they reach the internet, but the LAN can't reach
them. To give VMs addresses on your LAN, bridge the node's network card. The node's IP address
moves from the card to the bridge, so the network drops briefly when you apply it, and a
mistake can leave the node unreachable. This step is built so that doesn't strand you.

### Before you start

- **Use the console if you can** (keyboard and screen, IPMI, or the hypervisor's console for a
  nested node). Over SSH, your session dies the moment the card's old connection goes down, and
  any command typed after that never runs. The commands below are safe over SSH, but the console
  lets you see what happened if something goes wrong.
- **Keep the address.** With DHCP, the router hands out the lease by MAC address. A bridge gets a
  MAC of its own unless you give it the card's, and then the node comes back on a different
  address (and port forwards to it stop working). Every variant below sets the card's MAC on the
  bridge. A DHCP reservation for that MAC on your router makes it certain.
- **A spare port is safest.** If the node has a second, cabled network port, bridge that one
  instead (set `NIC` to it below). SSH on the first port is never touched.

### Find the card and what manages the network

```sh
# on the node
ip -br link                                    # the card that is UP: enp1s0, eno1, ...
NIC=enp1s0                                     # ← your card
MAC=$(cat /sys/class/net/$NIC/address); echo "$NIC $MAC"
systemctl is-active NetworkManager systemd-networkd networking 2>/dev/null
command -v netplan
```

| What that shows                                     | Usually on                       | Open the block |
| --------------------------------------------------- | -------------------------------- | -------------- |
| `NetworkManager` is `active`                        | Fedora, desktop installs         | **NetworkManager** |
| `netplan` is installed                              | Ubuntu Server                    | **netplan** |
| `networking` is `active` (`/etc/network/interfaces`) | Debian server installs           | **ifupdown** |
| only `systemd-networkd` is `active`                 | Debian cloud images, minimal setups | **systemd-networkd** |

Go by what it shows, not only by distribution: a Debian or Ubuntu install with a desktop uses
NetworkManager too.

### Set up an automatic rollback

Every variant except netplan uses an `at` job that undoes the change in 15 minutes unless you
cancel it. Unlike a `systemd-run` timer, an `at` job survives a reboot. Install `at` first:

<details>
<summary><b>Debian / Ubuntu</b></summary>

```sh
# on the node (--no-install-recommends: otherwise apt also installs a mail server)
sudo apt install -y --no-install-recommends at
```

</details>

<details>
<summary><b>Fedora</b></summary>

```sh
# on the node
sudo dnf install -y at && sudo systemctl enable --now atd
```

</details>

The rollback jobs go in their own `at` queue (`b`), so you cancel them without looking up a job
number:

```sh
# on the node, once the bridge works
sudo atq -q b                                    # the pending rollback
sudo atq -q b | cut -f1 | xargs -r sudo atrm     # cancel it
```

### Create the bridge

<details>
<summary><b>NetworkManager</b>: Fedora, and Debian / Ubuntu with a desktop</summary>

```sh
# on the node (NIC and MAC set above)
OLD="$(nmcli -g GENERAL.CONNECTION dev show "$NIC")"   # the card's current profile
echo "$OLD"                                            # e.g. "enp1s0" or "Wired connection 1"; must not be empty

sudo nmcli con add type bridge ifname br0 con-name br0 stp no bridge.mac-address "$MAC"
sudo nmcli con add type bridge-slave ifname "$NIC" master br0 con-name "br0-$NIC"
sudo nmcli con mod "$OLD" connection.autoconnect no    # or it can grab the card again at boot

# Rollback in 15 minutes unless cancelled:
echo "nmcli con del 'br0-$NIC' br0; nmcli con mod '$OLD' connection.autoconnect yes; nmcli con up '$OLD'" \
  | sudo at -q b now + 15 min

# Apply in the background, so it finishes even though SSH drops:
sudo systemd-run --unit=br0-apply sh -c "nmcli con up 'br0-$NIC'; nmcli con up br0"
```

`nmcli con up br0-$NIC` takes the card over from the old profile, so there is no separate
`nmcli con down` step. Don't run `nmcli con down` on the card's profile over SSH: that cuts the
session before the next command runs and leaves the node with no network.

</details>

<details>
<summary><b>netplan</b>: Ubuntu Server</summary>

First take the card out of the existing config: in the file under `/etc/netplan/` that mentions
it (`grep -l "$NIC" /etc/netplan/*.yaml`), delete the card's block under `ethernets:`. Then:

```sh
# on the node (NIC and MAC set above)
sudo tee /etc/netplan/01-br0.yaml >/dev/null <<EOF
network:
  version: 2
  ethernets:
    $NIC: { dhcp4: false, dhcp6: false }
  bridges:
    br0:
      interfaces: [$NIC]
      macaddress: $MAC
      dhcp4: true
      parameters: { stp: false, forward-delay: 0 }
EOF
sudo chmod 600 /etc/netplan/01-br0.yaml
sudo netplan try
```

`netplan try` applies the change and rolls it back by itself after 120 seconds unless you press
Enter, so it doesn't need the `at` job. If SSH survives (it should, with the same MAC), press
Enter; if it drops, wait two minutes and reconnect.

</details>

<details>
<summary><b>ifupdown</b>: Debian server installs</summary>

```sh
# on the node
sudo apt install -y bridge-utils
cat /etc/network/interfaces
```

After a fresh install, the file only has the loopback and the card (`allow-hotplug $NIC`,
`iface $NIC inet dhcp`, maybe `iface $NIC inet6 auto`), plus `source /etc/network/interfaces.d/*`.
Check that `/etc/network/interfaces.d/` is empty. If both are true, replace the whole file:

```sh
# on the node (NIC and MAC set above)
sudo cp /etc/network/interfaces /etc/network/interfaces.bak
sudo tee /etc/network/interfaces >/dev/null <<EOF
source /etc/network/interfaces.d/*

auto lo
iface lo inet loopback

# The card: no address of its own, it's a port of br0
auto $NIC
iface $NIC inet manual

# The bridge, with the card's MAC so DHCP gives it the card's address
auto br0
iface br0 inet dhcp
    hwaddress ether $MAC
    bridge_ports $NIC
    bridge_stp off
    bridge_fd 0
iface br0 inet6 auto
EOF
diff /etc/network/interfaces.bak /etc/network/interfaces
```

Check the `diff`: only the card's lines should be replaced by the `$NIC` and `br0` blocks. If the
old file had a static address, write `iface br0 inet static` instead of `dhcp` and move the
`address` and `gateway` lines under it.

Then arm the rollback and **reboot** to apply. Don't use `systemctl restart networking`: with
`allow-hotplug`, it doesn't take down the card's old DHCP client, and the reboot also proves the
bridge comes back at boot.

```sh
# on the node
echo 'cp /etc/network/interfaces.bak /etc/network/interfaces && systemctl reboot' \
  | sudo at -q b now + 15 min
sudo systemctl reboot
```

</details>

<details>
<summary><b>systemd-networkd</b></summary>

```sh
# on the node (NIC and MAC set above)
sudo tee /etc/systemd/network/10-br0.netdev >/dev/null <<EOF
[NetDev]
Name=br0
Kind=bridge
MACAddress=$MAC

[Bridge]
STP=no
EOF
sudo tee /etc/systemd/network/10-br0-port.network >/dev/null <<EOF
[Match]
Name=$NIC

[Network]
Bridge=br0
EOF
sudo tee /etc/systemd/network/10-br0.network >/dev/null <<EOF
[Match]
Name=br0

[Network]
DHCP=yes
EOF
ls /etc/systemd/network/ /run/systemd/network/ 2>/dev/null
```

networkd uses the first `.network` file (by name) that matches the card, so `10-br0-port.network`
must sort before the card's existing file (usually `50-…` or `90-…`). Then arm the rollback and
reboot to apply:

```sh
# on the node
echo 'rm -f /etc/systemd/network/10-br0*; systemctl reboot' | sudo at -q b now + 15 min
sudo systemctl reboot
```

</details>

### Check it, then cancel the rollback

Reconnect to the **same address as before**, then:

```sh
# on the node
ip -br addr show br0             # the node's usual address
ip -br link show master br0      # the card is listed: it's a port of br0
ip route | grep default          # default via ... dev br0
sudo atq -q b | cut -f1 | xargs -r sudo atrm     # cancel the rollback (not needed for netplan)
```

If you can't reconnect after a few minutes, wait for the rollback (15 minutes). If the node is
reachable on the console but at another address, the bridge works but didn't get the card's MAC:
check the `MAC` line in your variant, and the router's DHCP leases.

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

This is root's key in `/root/.ssh`, **not** virtdock's key from step 6 and not the `virtdock`
user's own: libvirtd runs as root, so that's the key it offers. Its comment is `root@<hostname>`.

Add each node's root key to `~virtdock/.ssh/authorized_keys` on the **other** nodes (append with
`tee -a`, as in step 6), and accept the host keys once from each side. Here one node connects to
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

Also:

- **Firewall:** live migration sends the VM's memory directly between the QEMU processes on
  TCP ports **49152–49215**. Open them on every node that receives VMs:
  `sudo firewall-cmd --permanent --add-port=49152-49215/tcp && sudo firewall-cmd --reload`.
  Debian's and Fedora Server's default zone only allows SSH; Fedora Workstation's already allows
  1025–65535. `sudo firewall-cmd --list-all` shows what the zone of the node's interface allows.
- **Names:** the nodes must resolve each other's hostnames. If they don't (a host called
  `fedora` or `debian` usually doesn't), use addresses in `migrationURI`:
  `qemu+ssh://virtdock@192.168.1.12/system`.
- **CPUs:** live migration between different CPU generations needs a CPU model both support. The
  default `host-model` usually works between similar machines; use a named model (e.g.
  `x86-64-v3`) for mixed hardware.
- **Storage:** with shared storage (NFS, Ceph…), mount it at the same path on every node (see
  [Shared storage over NFS](#shared-storage-over-nfs)). Without it, use *Copy storage*; the
  target needs a pool at the same path (step 4 does that for `/var/lib/libvirt/images`).
- **Time:** keep the clocks in sync (`chrony` or `systemd-timesyncd`, on by default on all three).

### Shared storage over NFS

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

## 10. Add the node in virtdock

In the virtdock UI (in the browser on your computer), go to **Nodes → Add node** and enter the
URI this prints (it adds the port only when it isn't 22):

```sh
# on the virtdock machine / your computer (NODE and NODE_PORT set as before)
echo "ssh://virtdock@$NODE$([ "$NODE_PORT" = 22 ] || echo ":$NODE_PORT")"
```

Or add it to the config:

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
| `unknown host key for hv1.lan:22` | The node's host key isn't trusted yet. Record it as in step 6 (for Kubernetes, patch the Secret's `known_hosts`; no restart needed), or set `ssh.acceptNewHostKeys: true`. |
| `unable to authenticate` on a node added to an existing virtdock | The node has a key, but not the one virtdock uses. Copy virtdock's line from a node that works (step 6, "Adding a node to a virtdock that already manages others"). |
| Step 9 test asks for `virtdock@...'s password` | The peer doesn't accept this node's **root** key; the `virtdock` user's or virtdock's key doesn't count here. Compare fingerprints as described in step 9. |
| A machine that used to log in gets `Permission denied (publickey)` | Its line in `~virtdock/.ssh/authorized_keys` was overwritten, often while adding another key in an editor. List the keys with `sudo ssh-keygen -lf ~virtdock/.ssh/authorized_keys` and add it back with `tee -a`. |
| `host key for hv1.lan:22 CHANGED (possible MITM)` | If you didn't just reinstall the node, find out why before going on. If you did, it has a new host key: remove the old line from virtdock's `known_hosts` (`ssh-keygen -R hv1.lan -f <file>`) and accept the new one. |
| `ssh` asks for `virtdock@hv1.lan's password` | The private key wasn't used: you ran the test on the node instead of where the private key is, or the key file doesn't exist (`Identity file ... not accessible`). The `virtdock` user has no password, so a password never works. |
| `unable to authenticate` (in virtdock) | The public key isn't in `~virtdock/.ssh/authorized_keys`, or the file or `.ssh` is writable by others (sshd then ignores it). Check `sudo journalctl -u ssh -n 20` (`sshd` on Fedora) on the node. |
| `authentication unavailable` / `Permission denied` from libvirt | The user isn't in the `libvirt` group, or was added after it last logged in. Check with `id virtdock`. |
| A message that socket forwarding was refused, once per node | Normal on Fedora (SELinux). virtdock uses `virt-ssh-helper` or `nc` instead; nothing to do. |
| Firewall tab: "Authorization failed" | Add the sudoers rule from step 7. |
| No UEFI / Secure Boot / TPM in the create VM wizard | `ovmf` / `edk2-ovmf` or `swtpm` is missing (step 3). Reconnect the node after installing. |
| VMs are very slow, `virt-host-validate` fails on `/dev/kvm` | Virtualization is off in the BIOS (step 1). |
| Fedora: VM won't start, "Permission denied" on its disk | SELinux label; see step 4. |
| Node unreachable after step 8 | Wait for the rollback (`at` queue `b`, 15 minutes), which puts the old config back. At the console, `ip -br addr` shows what happened. NetworkManager: often `nmcli con down` cut the SSH session before `nmcli con up br0` ran; run `sudo nmcli con up br0-$NIC; sudo nmcli con up br0`, or bring the old profile back with `sudo nmcli con up <old>`. |
| Node back after step 8, but on a different address | The bridge got its own MAC address, so DHCP gave it a new lease. Set the card's MAC on the bridge (`hwaddress ether`, `macaddress:`, `MACAddress=` or `bridge.mac-address`, depending on the variant) and reboot, or add a DHCP reservation. |
| `mkdir: cannot create directory '/var/lib/virtdock'` | You ran the package-install key commands (step 6) on a machine without the virtdock package, often the node. Use the block for how you run virtdock. |
| VM won't start: `Cannot access storage file '/mnt/...' (as uid:64055, ...): Permission denied` | The disk is on NFS and the QEMU user can't read it. Check the share as in [Shared storage over NFS](#shared-storage-over-nfs) step 4: `ls` denied means the NAS's permissions block unknown users (give Everyone read/write); a failed `chown` means root squash or NFSv4 (use No mapping and NFSv3). |
| Upload or new disk on NFS: `Failed to create file ...: Operation not permitted` | The NAS maps root to another user ("Map root to admin"), so libvirt can't set the file's owner. Use **No mapping**. |
| `nmcli: command not found` | The node doesn't use NetworkManager (normal on Debian servers). Use the ifupdown variant in step 8. |
