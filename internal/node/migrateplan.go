package node

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"libvirt.org/go/libvirtxml"

	"github.com/virtdock/virtdock/internal/hv"
)

// MigratePlan describes how a VM's disks relate to a migration target and
// which storage mode fits: what the migrate dialog proposes before the user
// confirms.
type MigratePlan struct {
	// Suggested is the CopyStorage value that fits the disks: "" (all disks
	// are on shared storage), "all" or "inc".
	Suggested string      `json:"suggested"`
	Disks     []PlanDisk  `json:"disks"`
	Issues    []PlanIssue `json:"issues"`
}

// PlanDisk is one disk of the VM as seen from both hosts.
type PlanDisk struct {
	Target   string `json:"target"` // vda, sda…
	Device   string `json:"device"` // disk, cdrom…
	Path     string `json:"path"`
	ReadOnly bool   `json:"readOnly"`
	// Pool and PoolType on the source; empty when the file isn't in a pool.
	Pool     string `json:"pool,omitempty"`
	PoolType string `json:"poolType,omitempty"`
	// Shared: the disk is on network storage both hosts use.
	Shared bool `json:"shared"`
	// OnTarget: a volume already exists at the same path on the target.
	OnTarget bool `json:"onTarget"`
	// TargetPool: the target pool a copy lands in: the one chosen, else the
	// one at the same directory, else the one with the most free space.
	TargetPool string `json:"targetPool,omitempty"`
	// TargetPath: where the disk is on the target when that differs from
	// Path (copied into another pool, or shared storage mounted elsewhere).
	TargetPath string `json:"targetPath,omitempty"`
	// SharedOn: the target's pool on the same storage (any name), for
	// shared disks found in a pool there.
	SharedOn string `json:"sharedOn,omitempty"`
	// Choices are the target pools a copy of this disk can go to (file
	// disks only); empty when the disk can only go to the same path. For a
	// shared disk: where it could be copied instead of staying.
	Choices         []PoolChoice `json:"choices,omitempty"`
	Backing         string       `json:"backing,omitempty"`
	BackingOnTarget bool         `json:"backingOnTarget"`
	Capacity        uint64       `json:"capacity"`
	Allocation      uint64       `json:"allocation"`
	// volume: the disk is defined as <source pool volume>, not a file.
	volume bool
}

// PoolChoice is a target pool a disk can be copied into.
type PoolChoice struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Path      string `json:"path"`
	Available uint64 `json:"available"`
	// Fits: there's room for what the disk uses now (its allocation).
	Fits bool `json:"fits"`
}

// PlanIssue is something the user should know before migrating. Level
// "error" means the migration will fail as planned; "warn" means it may not
// do what the user expects.
type PlanIssue struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

// sharedPoolTypes are libvirt pool types whose volumes every host reaches
// over the network, so the disk needn't be copied.
var sharedPoolTypes = []string{"netfs", "rbd", "iscsi", "iscsi-direct", "gluster", "sheepdog", "vstorage"}

// planStore is the part of hv.ExtDriver the planner reads.
type planStore interface {
	Pools(ctx context.Context) ([]hv.PoolState, error)
	Volumes(ctx context.Context, pool string) ([]hv.VolumeState, error)
	VolumeByPath(ctx context.Context, path string) (pool, name string, err error)
}

type poolInfo struct {
	name, typ, path string
	// key identifies the storage behind a network pool (storageKey); empty
	// for local pools, which are never the same storage on two hosts.
	key       string
	active    bool
	available uint64
}

// filePoolTypes are pools whose volumes are files in a directory: the
// pools a disk can be copied into under another name or path.
var filePoolTypes = []string{"dir", "fs", "netfs"}

// storageKey identifies what a network pool points at, so pools on two
// hosts can be matched whatever they're called or where they're mounted.
func storageKey(x libvirtxml.StoragePool) string {
	src := x.Source
	if src == nil {
		return ""
	}
	var hosts []string
	for _, h := range src.Host {
		hosts = append(hosts, strings.ToLower(h.Name))
	}
	slices.Sort(hosts)
	h := strings.Join(hosts, ",")
	dir := ""
	if src.Dir != nil {
		dir = strings.TrimRight(src.Dir.Path, "/")
	}
	switch x.Type {
	case "netfs", "gluster":
		if h == "" || dir == "" && src.Name == "" {
			return ""
		}
		return x.Type + "|" + h + "|" + dir + "|" + src.Name
	case "rbd", "sheepdog", "vstorage":
		if src.Name == "" {
			return ""
		}
		return x.Type + "|" + h + "|" + src.Name
	case "iscsi", "iscsi-direct":
		if len(src.Device) == 0 {
			return ""
		}
		return "iscsi|" + h + "|" + src.Device[0].Path
	}
	return ""
}

func poolInfos(ctx context.Context, s planStore) ([]poolInfo, error) {
	ps, err := s.Pools(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]poolInfo, 0, len(ps))
	for _, p := range ps {
		var x libvirtxml.StoragePool
		if err := x.Unmarshal(p.XML); err != nil {
			continue
		}
		pi := poolInfo{name: x.Name, typ: x.Type, key: storageKey(x), active: p.Active, available: p.Available}
		if x.Target != nil {
			pi.path = filepath.Clean(x.Target.Path)
		}
		out = append(out, pi)
	}
	return out, nil
}

func findPool(ps []poolInfo, name string) (poolInfo, bool) {
	i := slices.IndexFunc(ps, func(p poolInfo) bool { return p.name == name })
	if i < 0 {
		return poolInfo{}, false
	}
	return ps[i], true
}

// volumeInfo looks up a volume's state (sizes, backing file) by pool and name.
func volumeInfo(ctx context.Context, s planStore, pool, name string) (hv.VolumeState, string, bool) {
	vs, err := s.Volumes(ctx, pool)
	if err != nil {
		return hv.VolumeState{}, "", false
	}
	for _, v := range vs {
		if v.Name != name {
			continue
		}
		var x libvirtxml.StorageVolume
		backing := ""
		if x.Unmarshal(v.XML) == nil && x.BackingStore != nil {
			backing = x.BackingStore.Path
		}
		return v, backing, true
	}
	return hv.VolumeState{}, "", false
}

func onHost(ctx context.Context, s planStore, path string) (pool string, ok bool) {
	if path == "" {
		return "", false
	}
	p, _, err := s.VolumeByPath(ctx, path)
	return p, err == nil
}

// planMigration inspects the VM's disks (from its inactive XML) on the
// source and the target and proposes a storage mode. choose names the
// target pool to copy a disk into, by target device ("vda": "raspnas"); a
// disk on shared storage that's named there is copied too.
func planMigration(ctx context.Context, src, dst planStore, domXML string, choose map[string]string) (MigratePlan, error) {
	plan := MigratePlan{Disks: []PlanDisk{}, Issues: []PlanIssue{}}
	var dom libvirtxml.Domain
	if err := dom.Unmarshal(domXML); err != nil {
		return plan, fmt.Errorf("domain XML: %w", err)
	}
	srcPools, err := poolInfos(ctx, src)
	if err != nil {
		return plan, fmt.Errorf("source pools: %w", err)
	}
	dstPools, err := poolInfos(ctx, dst)
	if err != nil {
		return plan, fmt.Errorf("target pools: %w", err)
	}
	issue := func(level, format string, a ...any) {
		plan.Issues = append(plan.Issues, PlanIssue{Level: level, Msg: fmt.Sprintf(format, a...)})
	}

	if dom.Devices != nil {
		for _, dk := range dom.Devices.Disks {
			pd := PlanDisk{Device: dk.Device, ReadOnly: dk.ReadOnly != nil}
			if pd.Device == "" {
				pd.Device = "disk"
			}
			if dk.Target != nil {
				pd.Target = dk.Target.Dev
			}
			src0 := dk.Source
			switch {
			case src0 == nil:
				continue // empty CD-ROM drive
			case src0.Network != nil:
				pd.Path = src0.Network.Protocol + ":" + src0.Network.Name
				pd.PoolType = "network"
				pd.Shared = true
			case src0.Volume != nil:
				pd.Pool, pd.volume = src0.Volume.Pool, true
				if v, backing, ok := volumeInfo(ctx, src, src0.Volume.Pool, src0.Volume.Volume); ok {
					pd.Path, pd.Backing, pd.Capacity, pd.Allocation = v.Path, backing, v.Capacity, v.Allocation
				}
			case src0.File != nil:
				pd.Path = src0.File.File
			case src0.Block != nil:
				pd.Path = src0.Block.Dev
			}
			if pd.Path == "" && !pd.Shared {
				continue
			}
			if !pd.Shared {
				if pd.Pool == "" {
					pd.Pool, _ = onHost(ctx, src, pd.Path)
				}
				if p, ok := findPool(srcPools, pd.Pool); ok {
					pd.PoolType = p.typ
					// Shared only when the target has the same storage, under
					// whatever name and mount point.
					switch {
					case !slices.Contains(sharedPoolTypes, p.typ):
					case p.key == "":
						pd.Shared = true // can't tell what it points at: trust it, as before
					default:
						if i := slices.IndexFunc(dstPools, func(q poolInfo) bool { return q.key == p.key }); i >= 0 {
							q := dstPools[i]
							pd.Shared, pd.SharedOn = true, q.name
							if q.path != p.path && p.path != "" && q.path != "" {
								if rel, err := filepath.Rel(p.path, pd.Path); err == nil && !strings.HasPrefix(rel, "..") {
									pd.TargetPath = filepath.Join(q.path, rel)
								}
							}
						}
					}
				}
				if pd.Pool != "" && pd.Capacity == 0 {
					if v, backing, ok := volumeInfo(ctx, src, pd.Pool, filepath.Base(pd.Path)); ok && v.Path == pd.Path {
						pd.Backing, pd.Capacity, pd.Allocation = backing, v.Capacity, v.Allocation
					}
				}
			}
			// A shared disk the user asked to copy elsewhere is copied.
			if pd.Shared && choose[pd.Target] != "" && pd.PoolType != "network" {
				pd.Shared, pd.SharedOn, pd.TargetPath = false, "", ""
			}
			if !pd.Shared {
				pd.TargetPool, pd.OnTarget = onHost(ctx, dst, pd.Path)
				if !pd.OnTarget {
					dir := filepath.Dir(pd.Path)
					if i := slices.IndexFunc(dstPools, func(p poolInfo) bool { return p.path == dir }); i >= 0 {
						pd.TargetPool = dstPools[i].name
					}
				}
				_, pd.BackingOnTarget = onHost(ctx, dst, pd.Backing)
				writable := !pd.ReadOnly && pd.Device != "cdrom" && pd.Device != "floppy"
				if writable && isFileDisk(pd, srcPools) {
					pd.Choices = poolChoices(dstPools, pd.Allocation)
					placeDisk(&pd, dstPools, choose[pd.Target])
				}
			} else if !pd.ReadOnly && pd.Device == "disk" && isFileDisk(pd, srcPools) {
				// It can stay where it is, or be copied off the shared storage.
				pd.Choices = poolChoices(dstPools, pd.Allocation)
			}
			plan.Disks = append(plan.Disks, pd)
		}
	}

	// Disks that copy-storage would copy: local and writable. libvirt never
	// copies read-only disks (CD-ROMs), so those must already be there.
	var local []PlanDisk
	for _, d := range plan.Disks {
		switch {
		case d.Shared:
		case d.ReadOnly || d.Device == "cdrom" || d.Device == "floppy":
			if !d.OnTarget {
				issue("error", "%s (%s) is read-only and isn't on the target at the same path. libvirt doesn't copy it: eject it, or put the file on the target first.", d.Target, d.Path)
			}
		default:
			local = append(local, d)
		}
	}
	switch {
	case len(local) == 0:
		plan.Suggested = ""
	case !slices.ContainsFunc(local, func(d PlanDisk) bool { return d.Backing == "" || !d.BackingOnTarget || d.TargetPath != "" }):
		plan.Suggested = "inc"
	default:
		plan.Suggested = "all"
	}

	need := map[string]uint64{}
	for _, d := range local {
		switch {
		case d.TargetPath != "":
			if c := slices.IndexFunc(d.Choices, func(c PoolChoice) bool { return c.Name == d.TargetPool }); c >= 0 && d.Capacity > d.Choices[c].Available {
				issue("warn", "%s can grow to %s; %s on the target has %s free.", d.Target, humanBytes(d.Capacity), d.TargetPool, humanBytes(d.Choices[c].Available))
			}
			if _, ok := onHost(ctx, dst, d.TargetPath); ok {
				issue("error", "%s: %s already exists in %s on the target. Choose another pool, or rename or delete that file there first.", d.Target, filepath.Base(d.TargetPath), d.TargetPool)
			}
			need[d.TargetPool] += d.Allocation
		case d.OnTarget:
			issue("warn", "%s: %s already exists on the target. If that directory is shared storage (e.g. NFS mounted as a directory pool), choose \"Storage is on a shared location\"; otherwise copying overwrites the file there.", d.Target, d.Path)
		case d.TargetPool == "":
			issue("error", "%s: the target has no storage pool at %s, so the disk can't be copied there. Create a pool at that path on the target first.", d.Target, filepath.Dir(d.Path))
		default:
			need[d.TargetPool] += d.Allocation
		}
	}
	for dev, name := range choose {
		i := slices.IndexFunc(plan.Disks, func(d PlanDisk) bool { return d.Target == dev })
		switch {
		case i < 0:
			issue("error", "The VM has no disk %s.", dev)
		case !slices.ContainsFunc(plan.Disks[i].Choices, func(c PoolChoice) bool { return c.Name == name }):
			issue("error", "%s can't be copied into %s on the target: only active directory, filesystem and NFS pools can take it.", dev, name)
		}
	}
	for pool, n := range need {
		p, ok := findPool(dstPools, pool)
		switch {
		case !ok:
		case !p.active:
			issue("error", "Storage pool %q on the target isn't running. Start it first.", pool)
		case n > p.available:
			issue("error", "Storage pool %q on the target has %s free; the disks need about %s.", pool, humanBytes(p.available), humanBytes(n))
		}
	}
	return plan, nil
}

// isFileDisk tells whether a disk is a file in a directory-like pool (or in
// no pool), the kind that can be copied into another pool under another path.
func isFileDisk(d PlanDisk, srcPools []poolInfo) bool {
	if d.PoolType == "network" || strings.HasPrefix(d.Path, "/dev/") {
		return false
	}
	if p, ok := findPool(srcPools, d.Pool); ok {
		return slices.Contains(filePoolTypes, p.typ)
	}
	return true
}

// poolChoices lists the target's pools a disk using alloc bytes can be
// copied into: active and file-based, most free space first.
func poolChoices(dst []poolInfo, alloc uint64) []PoolChoice {
	var out []PoolChoice
	for _, p := range dst {
		if !p.active || !slices.Contains(filePoolTypes, p.typ) || p.path == "" {
			continue
		}
		out = append(out, PoolChoice{Name: p.name, Type: p.typ, Path: p.path, Available: p.available, Fits: p.available >= alloc})
	}
	// Most free space first; by name on a tie, so the pick doesn't change
	// from one look to the next.
	slices.SortFunc(out, func(a, b PoolChoice) int {
		return cmp.Or(cmp.Compare(b.Available, a.Available), strings.Compare(a.Name, b.Name))
	})
	return out
}

// placeDisk picks where a copied disk goes: the chosen pool; else the pool
// at the same directory (the disk keeps its path); else the pool with the
// most free space that fits it. TargetPath is set when the path changes.
func placeDisk(d *PlanDisk, dst []poolInfo, chosen string) {
	pick := chosen
	if pick == "" {
		if d.TargetPool != "" || d.OnTarget {
			return // same directory as on the source
		}
		for _, c := range d.Choices {
			if c.Fits {
				pick = c.Name
				break
			}
		}
	}
	p, ok := findPool(dst, pick)
	if !ok || !slices.ContainsFunc(d.Choices, func(c PoolChoice) bool { return c.Name == pick }) {
		return
	}
	d.TargetPool, d.OnTarget, d.TargetPath = p.name, false, ""
	if np := filepath.Join(p.path, filepath.Base(d.Path)); np != d.Path {
		d.TargetPath = np
	}
}

// MigratePlan reports how a VM's disks would be handled when migrating it to
// the target node, and which storage mode fits.
func (m *Manager) MigratePlan(ctx context.Context, srcID, domain, targetID string, choose map[string]string) (MigratePlan, error) {
	src, err := m.Get(srcID)
	if err != nil {
		return MigratePlan{}, err
	}
	dst, err := m.Get(targetID)
	if err != nil {
		return MigratePlan{}, fmt.Errorf("target: %w", err)
	}
	if src == dst {
		return MigratePlan{}, fmt.Errorf("source and target are the same node")
	}
	se, err := src.Ext()
	if err != nil {
		return MigratePlan{}, err
	}
	de, err := dst.Ext()
	if err != nil {
		return MigratePlan{}, fmt.Errorf("target: %w", err)
	}
	x, err := se.DomainXML(ctx, domain, true)
	if err != nil {
		return MigratePlan{}, err
	}
	plan, err := planMigration(ctx, se, de, x, choose)
	if err != nil {
		return plan, err
	}
	plan.Issues = append(plan.Issues, platformIssues(ctx, de, dst.cfg.Name, x)...)
	plan.Issues = append(plan.Issues, m.moreIssues(ctx, src, dst, domain, x)...)
	return plan, nil
}

// platformTarget is the part of hv.ExtDriver platformIssues reads.
type platformTarget interface {
	Capabilities(ctx context.Context) (string, error)
	DomainCapabilities(ctx context.Context, arch, machine, virtType string) (string, error)
}

// platformIssues checks that the target's QEMU can run the VM's machine
// type, and has its firmware (or can choose its own).
func platformIssues(ctx context.Context, dst platformTarget, dstName, domXML string) []PlanIssue {
	info, err := hv.DomainOS(domXML)
	if err != nil || info.Arch == "" {
		return nil
	}
	var issues []PlanIssue
	if caps, err := dst.Capabilities(ctx); err == nil && info.Machine != "" {
		if machines, err := hv.Machines(caps, info.Arch); err == nil && len(machines) > 0 && !slices.Contains(machines, info.Machine) {
			msg := fmt.Sprintf("The VM's machine type %s is newer than %s's QEMU supports, so it can't run there.", info.Machine, dstName)
			if best := newestLike(machines, info.Machine); best != "" {
				msg += fmt.Sprintf(" Shut the VM down, change its machine type to %s (the newest both nodes have), and start it again; or update QEMU on %s.", best, dstName)
			} else {
				msg += fmt.Sprintf(" Update QEMU on %s.", dstName)
			}
			issues = append(issues, PlanIssue{Level: "error", Msg: msg})
			return issues // the firmware check needs the machine type
		}
	}
	if info.Loader != "" && !info.AutoFirmware {
		if dc, err := dst.DomainCapabilities(ctx, info.Arch, info.Machine, "kvm"); err == nil {
			if paths, err := hv.FirmwarePaths(dc); err == nil && len(paths) > 0 && !slices.Contains(paths, info.Loader) {
				issues = append(issues, PlanIssue{Level: "warn", Msg: fmt.Sprintf(
					"The VM's firmware %s may not exist on %s, and it was chosen by hand, so virtdock can't swap in %s's own. If the migration fails, put the same file on %s, or set the VM's firmware to automatic (UEFI).",
					info.Loader, dstName, dstName, dstName)})
			}
		}
	}
	return issues
}

// newestLike returns the newest versioned machine type of the same family as
// want ("pc-q35-11.1" → the highest "pc-q35-X.Y" in have).
func newestLike(have []string, want string) string {
	i := strings.LastIndex(want, "-")
	if i < 0 {
		return ""
	}
	prefix := want[:i+1]
	best := ""
	for _, m := range have {
		v, ok := strings.CutPrefix(m, prefix)
		if !ok || !machineVersionRe.MatchString(v) {
			continue
		}
		if best == "" || compareVersions(v, strings.TrimPrefix(best, prefix)) > 0 {
			best = m
		}
	}
	return best
}

var machineVersionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)

// compareVersions compares dotted numbers: "10.2" < "11.0".
func compareVersions(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return cmp.Compare(x, y)
		}
	}
	return 0
}
