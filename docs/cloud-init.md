# Cloud images and cloud-init

The quickest way to a running Linux VM: copy a ready-made cloud image and let
[cloud-init](https://docs.cloud-init.io/) set it up on the first boot. Your account, SSH key,
packages and network settings are in place a minute after you click **Create VM**.

## Creating a VM from a cloud image

1. **Get an image into a storage pool** once: in the create wizard's image picker, or on the
   node's Storage tab, use **Download from URL…** (see [Images](nodes.md#images-iso-usb-and-disk-images)).
   For example Debian's `debian-13-genericcloud-amd64.qcow2` from
   [cloud.debian.org](https://cloud.debian.org/images/cloud/), or Ubuntu's
   `noble-server-cloudimg-amd64.img` from [cloud-images.ubuntu.com](https://cloud-images.ubuntu.com/).
   The wizard links the site for the OS you picked.
2. **Installation → Cloud image**, and choose it. virtdock copies the image into the VM's new
   disk (libvirt converts it to the disk's format) and grows that disk to the size you set under
   Storage. The image itself isn't changed, so the next VM can start from it too.
3. **First boot (cloud-init)**: fill in the form, or write the cloud-config yourself (below).

**Use an existing disk** boots an image in place, without copying. Tick the cloud-init box there
only for an image that hasn't been set up yet.

## Two ways to set it up

**Simple** is a form for what most VMs need: a user (with sudo), SSH public keys, an optional
password, the time zone, packages to install, the QEMU guest agent, commands to run, and DHCP or
a fixed address. *The cloud-config this makes* shows the YAML it writes; **Edit as YAML** carries
on from there in the editor, to add what the form doesn't have.

**cloud-config (YAML)** is for people who know cloud-init, or want to learn it: an editor for
user-data and, optionally, network-config, with **Add example** for common pieces (a user with an
SSH key, packages, commands, files, reboot when done).

virtdock remembers the user name, SSH keys and time zone for the next VM, in the browser. It
never stores the password.

## Checked as you type

The YAML is checked against cloud-init's own JSON schema (from cloud-init 26.2.1, the same one
`cloud-init schema` uses in the VM), with problems shown by line:

- **Not YAML**: tabs for indentation, a value with `: ` that needs quotes, wrong indentation.
- **Not read at all**: a first line that isn't exactly `#cloud-config`. Without it cloud-init
  ignores the whole file. This is the most common mistake.
- **Unknown keys**, with a suggestion: `package:` → *did you mean `packages`?*, `shel:` inside a
  user → `shell`.
- **Wrong types**: `permissions: 0644` is a number in YAML; it needs quotes. `package_upgrade: "yes"`
  is text, not true or false.
- **Deprecated keys** (`apt_update` → `package_update`), keys that appear twice, and no SSH key or
  password at all (you couldn't log in), as warnings.
- **network-config** (version 2 or 1) against cloud-init's network schemas, plus keys inside an
  interface that netplan would reject (`adresses`).

YAML is read the way cloud-init reads it (YAML 1.1: `yes` and `on` are booleans, `0644` is
octal). Errors stop the VM from being created; warnings don't. Shell scripts (`#!/bin/sh`), Jinja
templates, MIME multipart and `#include` are passed on unchecked.

## Talos Linux

Pick **Talos Linux** as the OS and use a Talos *nocloud* image (from the
[Image Factory](https://factory.talos.dev/)). The step becomes **Machine config**: paste
`controlplane.yaml` or `worker.yaml` from `talosctl gen config`. virtdock checks the outline
(`version`, `machine.type`, `cluster`); Talos checks the rest when it boots.

## How it works

virtdock writes a NoCloud seed disk: an ISO 9660 image labelled `cidata` with `meta-data` (a new
instance id and the hostname), `user-data` and, if given, `network-config`. It's uploaded into the
pool of the VM's first disk as `<vm>-cidata.iso` through libvirt's storage API, so it works on
every kind of node, and attached as a read-only CD. cloud-init runs once per instance id, so the
CD can stay attached; detach it in the Disks tab when you no longer need it.

- A password is turned into a SHA-512 crypt hash before it's written; the seed disk never holds
  the password itself.
- A **fixed address** applies to the first network interface. virtdock gives that interface a MAC
  address when the VM is created and matches on it, so the setting reaches the right interface.
- Non-admins can copy only images in a storage pool, in raw or qcow2 format, and without a backing
  file (a copy would include that file's contents).
