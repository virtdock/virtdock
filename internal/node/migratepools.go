package node

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"libvirt.org/go/libvirtxml"

	"github.com/virtdock/virtdock/internal/hv"
)

// sourceVolume is a copied disk's volume on the source, to delete after the
// move when asked to.
type sourceVolume struct{ pool, name, path string }

// storagePlan works out, for a migration to a virtdock node, where each disk
// ends up on the target: the disk moves to rewrite in the XML (a chosen
// pool, or shared storage mounted elsewhere), the disks libvirt copies, and
// their volumes on the source. It refuses choices that can't work, and
// moving a shut-off VM's definition to a target that doesn't have its disks.
func (m *Manager) storagePlan(ctx context.Context, src, dst *Node, domain string, req MigrateRequest, offline bool) (map[string]hv.DiskMove, []string, []sourceVolume, error) {
	se, err := src.Ext()
	if err != nil {
		return nil, nil, nil, err
	}
	de, err := dst.Ext()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("target: %w", err)
	}
	x, err := se.DomainXML(ctx, domain, true)
	if err != nil {
		return nil, nil, nil, err
	}
	plan, err := planMigration(ctx, se, de, x, req.DiskPools)
	if err != nil {
		return nil, nil, nil, err
	}
	moves := map[string]hv.DiskMove{}
	var copyDisks []string
	var vols []sourceVolume
	for dev, pool := range req.DiskPools {
		i := slices.IndexFunc(plan.Disks, func(d PlanDisk) bool { return d.Target == dev })
		if i < 0 {
			return nil, nil, nil, fmt.Errorf("the VM has no disk %s", dev)
		}
		if plan.Disks[i].TargetPool != pool {
			return nil, nil, nil, fmt.Errorf("%s can't be copied into %s on %s: only active directory, filesystem and NFS pools can take it", dev, pool, dst.cfg.Name)
		}
	}
	for _, d := range plan.Disks {
		writable := !d.ReadOnly && d.Device != "cdrom" && d.Device != "floppy"
		switch {
		case d.Shared:
			if d.volume && d.SharedOn != "" && d.SharedOn != d.Pool {
				moves[d.Target] = hv.DiskMove{Pool: d.SharedOn}
			} else if d.TargetPath != "" {
				moves[d.Target] = hv.DiskMove{Path: d.TargetPath}
			}
			continue
		case !writable:
			continue
		}
		// A local disk: copied, or already at the same path on the target.
		if req.CopyStorage == "" {
			// Moving a shut-off VM's definition alone would leave it pointing
			// at a disk the target doesn't have. (A running VM's migration
			// fails by itself in that case, and it keeps running here.)
			if offline && !d.OnTarget {
				return nil, nil, nil, fmt.Errorf("%s (%s) isn't on storage %s has; copy the storage, or choose a pool on %s for it", d.Target, d.Path, dst.cfg.Name, dst.cfg.Name)
			}
			continue
		}
		if d.TargetPath != "" {
			if req.CopyStorage == "inc" {
				return nil, nil, nil, errors.New("\"copy changes only\" needs each disk at the same path on the target; copy the whole storage to put it in another pool")
			}
			if _, _, err := de.VolumeByPath(ctx, d.TargetPath); err == nil {
				return nil, nil, nil, fmt.Errorf("%s already exists in %s on %s", filepath.Base(d.TargetPath), d.TargetPool, dst.cfg.Name)
			}
			if d.volume {
				moves[d.Target] = hv.DiskMove{Pool: d.TargetPool}
			} else {
				moves[d.Target] = hv.DiskMove{Path: d.TargetPath}
			}
		}
		copyDisks = append(copyDisks, d.Target)
		if pool, name, err := se.VolumeByPath(ctx, d.Path); err == nil {
			vols = append(vols, sourceVolume{pool, name, d.Path})
		}
	}
	return moves, copyDisks, vols, nil
}

// deleteSourceDisks deletes the copied disks' volumes on the source after a
// move, except any another VM on the source still uses. Failures are
// warnings: the VM already runs on the target.
func (m *Manager) deleteSourceDisks(ctx context.Context, src *Node, domain string, vols []sourceVolume) {
	se, err := src.Ext()
	if err != nil {
		m.bus.Log("warn", src.cfg.ID, "virtdock", fmt.Sprintf("%s moved, but its old disks on %s weren't deleted: %v", domain, src.cfg.Name, err))
		return
	}
	used := map[string]bool{}
	for _, d := range src.Domains() {
		if d.Name == domain {
			continue
		}
		x, err := se.DomainXML(ctx, d.Name, true)
		if err != nil {
			continue
		}
		var dom libvirtxml.Domain
		if dom.Unmarshal(x) != nil || dom.Devices == nil {
			continue
		}
		for _, dk := range dom.Devices.Disks {
			switch s := dk.Source; {
			case s == nil:
			case s.File != nil:
				used[s.File.File] = true
			case s.Volume != nil:
				used[s.Volume.Pool+"/"+s.Volume.Volume] = true
			}
		}
	}
	for _, v := range vols {
		if used[v.path] || used[v.pool+"/"+v.name] {
			m.bus.Log("info", src.cfg.ID, "virtdock", fmt.Sprintf("kept %s on %s: another VM uses it", v.path, src.cfg.Name))
			continue
		}
		if err := se.DeleteVolume(ctx, v.pool, v.name); err != nil {
			m.bus.Log("warn", src.cfg.ID, "virtdock", fmt.Sprintf("%s moved, but deleting its old disk %s on %s failed: %v", domain, v.path, src.cfg.Name, err))
			continue
		}
		m.bus.Log("info", src.cfg.ID, "virtdock", fmt.Sprintf("deleted %s on %s after moving %s", v.path, src.cfg.Name, domain))
	}
}
