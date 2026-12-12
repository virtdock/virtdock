# virtdock node setup (dry run: nothing was changed): rogerpc

CachyOS, 2026-12-12 19:57. Run again at any time: steps that are done already are skipped.

## What was done

| Step | Result |
| ---- | ------ |
| Install QEMU, libvirt, UEFI and TPM support, and the NFS client | would do |
| Start libvirt, and start it at boot | would do |
| Create the NAT network "default" and start it at boot | would do |
| Create the storage pool "default" (/var/lib/libvirt/images) and start it at boot | would do |
| Create the user virtdock (libvirt and system logs, no password) | would do |
| Make sure the SSH server runs | done before |
| Let virtdock use the firewall and restart or shut down the host (sudo, those commands only) | would do |
| Let VMs use disks on NFS shares (SELinux) | done before |
| Check that virtdock can reach libvirt and that /dev/kvm exists | would do |

## Left to do

1. **Optional: a bridge to the LAN**, so VMs get addresses on your network instead of behind NAT (`default`, 192.168.122.0/24). It changes how this machine itself connects, so do it at the console or with the rollback the guide sets up: [step 8](https://github.com/virtdock/virtdock/blob/main/docs/node-setup.md#8-optional-a-bridge-to-the-lan).
2. **Optional: firewalld**, for virtdock's Firewall tab. `sudo pacman -S --needed firewalld && sudo systemctl enable --now firewalld && sudo firewall-cmd --permanent --add-service=ssh && sudo firewall-cmd --reload` (turn off `ufw` first if you use it).
3. **Optional: PCI passthrough** (a GPU or a disk controller for one VM) needs VT-d / AMD-Vi turned on in the BIOS, and `intel_iommu=on` on the kernel command line on Intel.
4. **Moving VMs between nodes** needs a few more things (root SSH keys between the nodes, open ports, matching networks): see [Migrating VMs](https://github.com/virtdock/virtdock/blob/main/docs/migration.md). Shared storage on NFS needs `no_root_squash` in the NAS's export, or QEMU can't create disks there.

## Details

- virtdock logs in as `virtdock` with its own SSH key; the user has no password and is in the groups `libvirt` and the system-log group.
- The full output of every command is in `/var/log/virtdock-node.log`.
- The steps follow [Setting up a new node](https://github.com/virtdock/virtdock/blob/main/docs/node-setup.md), which explains each one.
