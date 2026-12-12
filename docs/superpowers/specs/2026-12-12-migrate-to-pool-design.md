# Migrate a VM into a chosen storage pool

Date: 2026-12-12. Repo: `virtdock`.

## Why

The user has VMs on node `fedora` in its local `default` pool and wants to move them to node
`virt2`, onto the NAS pools `raspnas` or `rpinas`, and keep them running there. The migrate
dialog can't do that: "Copy storage" always copies a disk to the **same path** on the target,
so it only ever offers "→ pool default on virt2".

## Goals

- In the migrate dialog, choose which of the **target node's** pools each copied disk lands in,
  and have the VM run from there afterwards (live migration, and shut-off moves).
- Work whether or not the nodes name or mount their pools the same way: storage is matched by
  what a pool points at, not by its name.
- Never treat a disk as "shared" unless the target really has that same storage.
- Optionally delete the source's disk files after a successful move.

## Non-goals

- Moving disks between pools **without** changing node (a "move storage" action on one node).
- Converting disk formats (qcow2 ↔ raw) or copying into block-based pools (LVM, Ceph RBD,
  iSCSI) in this round: targets are pools whose volumes are files.

## Anti-goals

- A migration that reports success but leaves the VM pointing at a disk the target doesn't
  have.
- Deleting a disk that something still needs.

## Approaches considered

1. **Pick the pool, libvirt copies into it during the migration** (chosen). virtdock already
   rewrites the VM's XML for the target during a migration (`migrateXML` in
   `internal/hv/libvirt.go`: security labels, firmware). It also rewrites each copied disk's
   source path to the chosen pool's directory; libvirt mirrors the data there over NBD while
   the VM runs. Shut-off VMs already go through the same path (started paused for the copy,
   `ColdCopy`).
2. **Copy the disk files through virtdock first, then move the VM.** Only works with the VM
   shut off, slower (data passes through the virtdock machine), and a second copy mechanism.
   Rejected.

There is one sensible way; the user agreed to the shape (dialog sketch below).

## Decided with the user

- Choose the target pool from the target node's pool list.
- Pools on the two nodes may or may not have the same names; compare what they point at.
- "Afterwards" gets an option to delete the disks on the source, off by default. If it's not
  chosen, the leftover files can be deleted later from virtdock (Storage tab, as today).

## Design

### Storage identity: "is this the same storage?"

From each pool's XML, an identity key:

| Pool type | Same storage when |
| --------- | ----------------- |
| `netfs` | same source host and same exported directory (host compared as written and as resolved address; trailing slashes ignored) |
| `gluster` | same host(s) and volume name |
| `rbd` | same monitors and pool name |
| `iscsi`, `iscsi-direct` | same host and target IQN |
| `dir`, `fs`, `logical`, others | never the same across nodes |

A directory pool that sits inside an NFS mount is recognised as before (the existing warning
in `migrateplan.go` about a file already existing at the target path stays).

### Per disk, in the plan (`internal/node/migrateplan.go`)

Today `Shared` is set from the **source** pool's type alone (`sharedPoolTypes`), without
checking the target. New behaviour, per disk:

- **On the same storage on the target** (identity match): `Shared`, nothing copied. If the
  target mounts it elsewhere (node1 `/mnt/nas`, node2 `/srv/nas`), the disk's path is rewritten
  to the target's mount point. The plan names the target pool ("on the same NAS share as
  virt2's `synology`").
- **Network-type pool with no match on the target:** not shared; must be copied. Choosing
  "Storage is on a shared location" for it is an error in the checks.
- **Network disks defined directly in the VM** (`<source protocol="rbd|iscsi|gluster|nbd">`,
  no pool, common with Ceph) stay trusted as shared, as today, so working setups don't break.
  If the target has a pool of that protocol and none matches the disk's host and name, the
  check warns ("virt2 has no Ceph pool for rbd:vms/web-01; make sure it can reach it"), but
  doesn't block. *(builder-check call)*
- **Only the disks that are copied are passed to libvirt** (`VIR_MIGRATE_PARAM_MIGRATE_DISKS`),
  so shared disks are never copied onto themselves. "Copy changes only" is offered only when
  no disk changes pool (libvirt's flag applies to all disks at once).
- **To be copied:** the plan lists the candidate target pools: active, file-based (`dir`, `fs`,
  `netfs`), each with free space and whether the disk fits. A disk fits when the pool's free
  space covers its **allocation** (what it uses now), as the existing check does
  (`migrateplan.go:240`); when its **capacity** is larger than the free space, the check adds
  a warning ("vda can grow to 20 GiB; raspnas has 10 GiB free"), not an error. Default: the
  pool at the same path if there is one (today's behaviour), else the one with the most free
  space. *(builder-check call: thin disks onto a NAS must stay possible)*
- **Disks that aren't files** (LVM `logical` volumes, raw block devices) keep today's
  behaviour: copied to the same path on the target, no pool picker. Converting them into file
  disks is out of scope (see Non-goals). *(builder-check call)*
- A volume with the disk's file name already in the chosen target pool is an error ("vm1.qcow2
  already exists in raspnas on virt2"), unless it is the same storage as the source (then it's
  the disk itself, shared).

### Request (`MigrateRequest`, `internal/node/manager.go`)

Adds a per-disk target pool: `diskPools: {"vda": "raspnas", ...}` (by target device). Disks not
listed keep today's behaviour. Also `deleteSourceDisks: bool`. The server re-runs the plan
and refuses a request that doesn't fit it (unknown pool, no room, name taken).

### Migration (`internal/hv/libvirt.go`)

- In `migrateXML`, rewrite each listed disk's `<source file=...>` to
  `<target pool path>/<file name>` in both the destination XML and the persistent XML. Disks
  defined as `<source pool=... volume=...>` get the target pool name instead.
- The empty target volume is created before the migration by virtdock in the chosen pool, with
  the source's format and capacity (`StorageVolCreateXML`, already used in
  `libvirt_ext.go:522`), rather than relying on libvirt's pre-create, so the pool choice is
  explicit and errors are clear. If the migration fails, volumes virtdock created for it are
  deleted again.
- Rewriting paths is also used for shared storage mounted at a different path on the target
  (no copy, no volume created).

### Afterwards: delete the source disks

New checkbox under "Afterwards": **Delete the disks on <source> after the move**, off by
default, only enabled when at least one disk is copied and "Remove the definition from
<source>" is ticked. Runs only after the migration job succeeded and the VM is confirmed on the
target. Deletes only the copied disks' source volumes; never a disk on storage shared with
the target, never a disk another VM on the source still uses (same check as the Storage tab's
"Used by"), never a read-only/CD-ROM image. Each deletion is logged; a failure to delete is a
warning on the job, not a failed migration.

### Dialog (`web/src/lib/components/MigrateDialog.svelte`)

```
STORAGE
 vda  /var/lib/libvirt/images/vm1.qcow2   local · 20 GiB (1.4 GiB used)
      Copy to:  [ raspnas — /mnt/raspnas · 2 TiB free            ▾ ]
                  default — /var/lib/libvirt/images · 10 GiB free
                  nas — /mnt/nas · 1.3 TiB free
                  raspnas — /mnt/raspnas · 2 TiB free
                  rpinas — /mnt/rpinas · 932 GiB free
 vdb  /mnt/nas/data.qcow2   on the same NAS share as virt2's nas · stays
 ...
AFTERWARDS
 [x] Keep the VM defined on the destination
 [x] Remove the definition from fedora
 [ ] Delete the disks on fedora after the move (vda, 20 GiB)
```

The existing mode radios (shared / copy storage / copy changes only) stay; the per-disk line
shows what each disk will do under the chosen mode. With one disk to copy the pool picker is
inline; with several, one picker applies to all, with "Different pool per disk ▸".

## Constraints

- libvirt copies over NBD; the existing peer-to-peer migration and its firewall requirements
  stay as they are (docs/migration.md).
- Fedora and Debian nodes, mixed; pools may differ in name, path and set.
- Migrations to hosts outside virtdock (`DestURI`) have no pool list: unchanged behaviour.

## Left to the builder

- How pool XML is parsed for the identity (libvirtxml is already used).
- Exact wording of plan lines and check messages, following the existing ones in
  `migrateplan.go` / `migratechecks.go`.
- Resolving NAS host names for the identity comparison (and what to do when resolution fails:
  compare as written).
- Tests: extend `migrateplan_test.go`'s fake stores with source hosts and mount points.
