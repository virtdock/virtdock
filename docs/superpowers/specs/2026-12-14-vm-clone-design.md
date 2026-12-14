# VM clone — design

## Intent

Let a user make a new VM that is configured exactly like an existing one,
without copying any disk contents. The clone gets fresh, empty disks of the
same size, format and pool, a new name, and new identity (UUID, MACs). Use
it to stamp out another VM like one already tuned, then install or
provision it.

## Goals

- "Clone" action on the VM page, opening a dialog.
- Copies the source's whole saved definition, including hardware added
  after creation and hand-edited XML.
- New empty volume per disk: same capacity and format, same pool by default.
- Options: new name, per-disk volume name, per-disk pool, start after clone,
  keep passthrough devices.

## Non-goals

- Copying disk contents, snapshots, or EFI/TPM state.
- Cloning to another node (clone, then migrate).
- Tags (dropped for now).

## Anti-goals

- A clone that shares anything that must be unique with its source: same
  disk file, MAC, UUID, NVRAM file or fixed console port.
- A clone that lets an operator get what they could not create directly
  (host bridges, shared host directories, passthrough, arbitrary host paths).

## Approaches

- **A. Server-side clone from the source's saved XML (picked).** Exact
  copy of everything; only the identity fields and disks change.
- B. Prefill the create wizard from the source. Rejected: the wizard's
  request cannot represent everything a VM can hold, so devices and edits
  would be lost silently.

## Design

**API.** `POST /api/nodes/{id}/domains/{name}/clone` (operator+; long
timeout like create), body:

```json
{
  "name": "web-02",
  "title": "",
  "disks": [{ "target": "vda", "pool": "default", "name": "web-02.qcow2" }],
  "keepHostdevs": false,
  "start": false
}
```

Disks left out of `disks` get defaults (source pool, suggested volume
name). `?dryRun=true` creates nothing and returns the resolved plan: each
disk's target, size, format, pool and volume name, plus the XML. The dialog
calls the dry run to fill its defaults and again whenever the name changes.

**Transform** (new function in `internal/virt`, unit-tested), applied to
the source's *inactive* XML, so a running source is fine:

- name ← new name; drop `<uuid>`; title ← the request's title (the dialog
  prefills the source's); keep description and metadata.
- every `<interface>`: drop `<mac>` (libvirt assigns a new one); drop
  `<target dev>` (the host tap name); PCI addresses are kept.
- `<graphics>`: drop a fixed `port`/`websocket`, set autoport.
- `<os><nvram>`: drop the path, keep the template, so libvirt makes a fresh
  variable store named for the new VM.
- TPM: unchanged element; the new UUID gives it fresh state.
- `<disk device="disk">` with a file/volume source: point at the new
  volume. Drop `<backingStore>`: the new disk is a standalone empty image
  of the source's virtual size. CD-ROM/floppy drives are kept as they are.
- `<hostdev>`: removed unless `keepHostdevs`.
- Snapshots and the source's autostart flag are not copied.

**Volumes.** For each source disk, look up its pool and volume
(`VolumeByPath`) for capacity and format. A disk outside any pool, or a
network disk, cannot be cloned: the clone fails with a message naming the
disk (its size is unknown to libvirt). Volumes are created, then the domain
is defined, with the same rollback as create (delete created volumes if any
step fails). Name clash with an existing VM or volume → error before
creating anything.

**Policy.** The clone runs the same checks as create on the resulting
definition: non-admins cannot clone a VM with bridge/direct NICs, shared
filesystems or (kept) hostdevs, and new disks go only into pools.

**UI.** `CloneDialog.svelte`, styled after `MigrateDialog`: name field
(default `<source>-clone`), title field (shown when the source has one), a row per disk with volume name (prefilled:
source volume name with the source VM name replaced by the new one, else
`<new>-<target>.<ext>`) and pool select, "Keep passthrough devices"
checkbox (shown only when the source has any, off by default), "Start after
cloning" checkbox. On success, navigate to the new VM's page.

## Left to the builder

- Exact name-suggestion code; reuse of create's helpers for volume XML.
- Mock driver support for tests.
