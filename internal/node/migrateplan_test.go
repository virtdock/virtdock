package node

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/virtdock/virtdock/internal/hv"
)

// fakeStore is a host's storage: pools by name, each with a type, a
// directory, free space and volumes (path → backing file).
type fakeStore struct {
	pools map[string]fakePool
}

type fakePool struct {
	typ, dir string
	src      string // "host:/export" for network pools
	free     uint64
	inactive bool
	vols     map[string]string // path → backing path
}

func (f fakeStore) Pools(context.Context) ([]hv.PoolState, error) {
	var out []hv.PoolState
	for name, p := range f.pools {
		source := ""
		if host, dir, ok := strings.Cut(p.src, ":"); ok {
			source = fmt.Sprintf(`<source><host name=%q/><dir path=%q/></source>`, host, dir)
		}
		x := fmt.Sprintf(`<pool type=%q><name>%s</name>%s<target><path>%s</path></target></pool>`, p.typ, name, source, p.dir)
		out = append(out, hv.PoolState{XML: x, Active: !p.inactive, Available: p.free})
	}
	return out, nil
}

func (f fakeStore) Volumes(_ context.Context, pool string) ([]hv.VolumeState, error) {
	p, ok := f.pools[pool]
	if !ok {
		return nil, fmt.Errorf("no pool %s", pool)
	}
	var out []hv.VolumeState
	for path, backing := range p.vols {
		x := "<volume><name>v</name>"
		if backing != "" {
			x += "<backingStore><path>" + backing + "</path></backingStore>"
		}
		x += "</volume>"
		name := path[strings.LastIndex(path, "/")+1:]
		out = append(out, hv.VolumeState{Name: name, Path: path, Capacity: 20 << 30, Allocation: 5 << 30, XML: x})
	}
	return out, nil
}

func (f fakeStore) VolumeByPath(_ context.Context, path string) (string, string, error) {
	for name, p := range f.pools {
		if _, ok := p.vols[path]; ok {
			return name, path[strings.LastIndex(path, "/")+1:], nil
		}
	}
	return "", "", fmt.Errorf("no volume %s", path)
}

const imgDir = "/var/lib/libvirt/images"

func domWith(disks ...string) string {
	return "<domain type='kvm'><name>vm</name><devices>" + strings.Join(disks, "") + "</devices></domain>"
}

func fileDisk(dev, path string) string {
	return fmt.Sprintf(`<disk type='file' device='disk'><source file=%q/><target dev=%q/></disk>`, path, dev)
}

func cdrom(dev, path string) string {
	return fmt.Sprintf(`<disk type='file' device='cdrom'><source file=%q/><target dev=%q/><readonly/></disk>`, path, dev)
}

func localPool(free uint64, vols map[string]string) fakeStore {
	return fakeStore{pools: map[string]fakePool{"default": {typ: "dir", dir: imgDir, free: free, vols: vols}}}
}

func levels(p MigratePlan) string {
	var s []string
	for _, i := range p.Issues {
		s = append(s, i.Level)
	}
	return strings.Join(s, ",")
}

func TestPlanMigration(t *testing.T) {
	disk := imgDir + "/vm.qcow2"
	base := imgDir + "/debian.qcow2"
	cases := []struct {
		name          string
		src, dst      fakeStore
		dom           string
		want, issues  string
		wantIssueText string
	}{
		{
			name: "local disk, target has the pool: copy all",
			src:  localPool(100<<30, map[string]string{disk: ""}),
			dst:  localPool(100<<30, nil),
			dom:  domWith(fileDisk("vda", disk)),
			want: "all",
		},
		{
			name: "backing image on both: copy changes only",
			src:  localPool(100<<30, map[string]string{disk: base, base: ""}),
			dst:  localPool(100<<30, map[string]string{base: ""}),
			dom:  domWith(fileDisk("vda", disk)),
			want: "inc",
		},
		{
			name: "backing image only on the source: copy all",
			src:  localPool(100<<30, map[string]string{disk: base, base: ""}),
			dst:  localPool(100<<30, nil),
			dom:  domWith(fileDisk("vda", disk)),
			want: "all",
		},
		{
			name: "NFS pool: shared",
			src:  fakeStore{pools: map[string]fakePool{"nfs": {typ: "netfs", dir: "/mnt/vms", vols: map[string]string{"/mnt/vms/vm.qcow2": ""}}}},
			dst:  fakeStore{pools: map[string]fakePool{"nfs": {typ: "netfs", dir: "/mnt/vms", vols: map[string]string{"/mnt/vms/vm.qcow2": ""}}}},
			dom:  domWith(fileDisk("vda", "/mnt/vms/vm.qcow2")),
			want: "",
		},
		{
			name: "network disk: shared",
			src:  localPool(100<<30, nil),
			dst:  localPool(100<<30, nil),
			dom:  domWith(`<disk type='network' device='disk'><source protocol='rbd' name='pool/vm'/><target dev='vda'/></disk>`),
			want: "",
		},
		{
			name: "no pool at that path on the target: copied into another",
			src:  localPool(100<<30, map[string]string{disk: ""}),
			dst:  fakeStore{pools: map[string]fakePool{"other": {typ: "dir", dir: "/srv/vms", free: 100 << 30}}},
			dom:  domWith(fileDisk("vda", disk)),
			want: "all",
		},
		{
			name:          "no pool on the target a file can go to",
			src:           localPool(100<<30, map[string]string{disk: ""}),
			dst:           fakeStore{pools: map[string]fakePool{"vg": {typ: "logical", dir: "/dev/vg", free: 100 << 30}}},
			dom:           domWith(fileDisk("vda", disk)),
			want:          "all",
			issues:        "error",
			wantIssueText: "no storage pool at " + imgDir,
		},
		{
			name:          "not enough space on the target",
			src:           localPool(100<<30, map[string]string{disk: ""}),
			dst:           localPool(1<<30, nil),
			dom:           domWith(fileDisk("vda", disk)),
			want:          "all",
			issues:        "error",
			wantIssueText: "1.0 GiB free",
		},
		{
			name:          "target pool not running",
			src:           localPool(100<<30, map[string]string{disk: ""}),
			dst:           fakeStore{pools: map[string]fakePool{"default": {typ: "dir", dir: imgDir, inactive: true}}},
			dom:           domWith(fileDisk("vda", disk)),
			want:          "all",
			issues:        "error",
			wantIssueText: "isn't running",
		},
		{
			name:          "same file already on the target: warn",
			src:           localPool(100<<30, map[string]string{disk: ""}),
			dst:           localPool(100<<30, map[string]string{disk: ""}),
			dom:           domWith(fileDisk("vda", disk)),
			want:          "all",
			issues:        "warn",
			wantIssueText: "already exists on the target",
		},
		{
			name:          "ISO in the CD-ROM missing on the target",
			src:           localPool(100<<30, map[string]string{disk: "", imgDir + "/x.iso": ""}),
			dst:           localPool(100<<30, nil),
			dom:           domWith(fileDisk("vda", disk), cdrom("sda", imgDir+"/x.iso")),
			want:          "all",
			issues:        "error",
			wantIssueText: "read-only",
		},
		{
			name: "only a CD-ROM that's on both, empty drive ignored",
			src:  localPool(100<<30, map[string]string{imgDir + "/x.iso": ""}),
			dst:  localPool(100<<30, map[string]string{imgDir + "/x.iso": ""}),
			dom:  domWith(cdrom("sda", imgDir+"/x.iso"), `<disk type='file' device='cdrom'><target dev='sdb'/><readonly/></disk>`),
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := planMigration(context.Background(), c.src, c.dst, c.dom, nil)
			if err != nil {
				t.Fatal(err)
			}
			if p.Suggested != c.want {
				t.Errorf("suggested %q, want %q (disks %+v)", p.Suggested, c.want, p.Disks)
			}
			if got := levels(p); got != c.issues {
				t.Errorf("issues %q, want %q: %+v", got, c.issues, p.Issues)
			}
			if c.wantIssueText != "" && (len(p.Issues) == 0 || !strings.Contains(p.Issues[0].Msg, c.wantIssueText)) {
				t.Errorf("issue text: want %q in %+v", c.wantIssueText, p.Issues)
			}
		})
	}
}

func TestPlanMigrationReportsDisks(t *testing.T) {
	disk := imgDir + "/vm.qcow2"
	p, err := planMigration(context.Background(),
		localPool(100<<30, map[string]string{disk: ""}), localPool(100<<30, nil), domWith(fileDisk("vda", disk)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Disks) != 1 {
		t.Fatalf("disks: %+v", p.Disks)
	}
	d := p.Disks[0]
	if d.Target != "vda" || d.Pool != "default" || d.PoolType != "dir" || d.Shared || d.OnTarget || d.TargetPool != "default" || d.Allocation != 5<<30 {
		t.Errorf("disk: %+v", d)
	}
}

// The user's case: fedora's local default pool, virt2 with NFS pools that
// may be named and mounted differently.
func TestPlanMigrationPools(t *testing.T) {
	disk := imgDir + "/vm.qcow2"
	nas := func(dir, src string, vols map[string]string) fakePool {
		return fakePool{typ: "netfs", dir: dir, src: src, free: 2 << 40, vols: vols}
	}
	virt2 := fakeStore{pools: map[string]fakePool{
		"default":  {typ: "dir", dir: imgDir, free: 10 << 30},
		"raspnas":  nas("/mnt/raspnas", "192.168.1.96:/mnt/nvme01", nil),
		"synology": nas("/srv/nas", "192.168.1.30:/volume1/virtdock/", nil),
	}}
	plan := func(t *testing.T, src, dst fakeStore, dom string, choose map[string]string) MigratePlan {
		t.Helper()
		p, err := planMigration(context.Background(), src, dst, dom, choose)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("same NAS share under another name and mount point", func(t *testing.T) {
		src := fakeStore{pools: map[string]fakePool{"nas": nas("/mnt/nas", "192.168.1.30:/volume1/virtdock", map[string]string{"/mnt/nas/vm.qcow2": ""})}}
		p := plan(t, src, virt2, domWith(fileDisk("vda", "/mnt/nas/vm.qcow2")), nil)
		d := p.Disks[0]
		if p.Suggested != "" || !d.Shared || d.SharedOn != "synology" || d.TargetPath != "/srv/nas/vm.qcow2" {
			t.Fatalf("suggested %q, disk %+v", p.Suggested, d)
		}
	})
	t.Run("NAS pool the target doesn't have: copied", func(t *testing.T) {
		src := fakeStore{pools: map[string]fakePool{"other": nas("/mnt/other", "10.0.0.9:/vms", map[string]string{"/mnt/other/vm.qcow2": ""})}}
		p := plan(t, src, virt2, domWith(fileDisk("vda", "/mnt/other/vm.qcow2")), nil)
		d := p.Disks[0]
		if p.Suggested != "all" || d.Shared || d.TargetPool != "raspnas" || d.TargetPath != "/mnt/raspnas/vm.qcow2" {
			t.Fatalf("suggested %q, disk %+v", p.Suggested, d)
		}
	})
	t.Run("chosen pool", func(t *testing.T) {
		p := plan(t, localPool(100<<30, map[string]string{disk: ""}), virt2, domWith(fileDisk("vda", disk)), map[string]string{"vda": "raspnas"})
		d := p.Disks[0]
		if p.Suggested != "all" || d.TargetPool != "raspnas" || d.TargetPath != "/mnt/raspnas/vm.qcow2" || levels(p) != "" {
			t.Fatalf("suggested %q, disk %+v, issues %+v", p.Suggested, d, p.Issues)
		}
		if len(d.Choices) != 3 || d.Choices[0].Available < d.Choices[2].Available || !d.Choices[0].Fits {
			t.Errorf("choices %+v", d.Choices)
		}
	})
	t.Run("same path pool stays the default", func(t *testing.T) {
		p := plan(t, localPool(100<<30, map[string]string{disk: ""}), virt2, domWith(fileDisk("vda", disk)), nil)
		if d := p.Disks[0]; d.TargetPool != "default" || d.TargetPath != "" {
			t.Fatalf("disk %+v", d)
		}
	})
	t.Run("copy changes only isn't suggested when the pool changes", func(t *testing.T) {
		base := imgDir + "/debian.qcow2"
		dst := fakeStore{pools: map[string]fakePool{"default": {typ: "dir", dir: imgDir, free: 100 << 30, vols: map[string]string{base: ""}}, "raspnas": virt2.pools["raspnas"]}}
		p := plan(t, localPool(100<<30, map[string]string{disk: base, base: ""}), dst, domWith(fileDisk("vda", disk)), map[string]string{"vda": "raspnas"})
		if p.Suggested != "all" {
			t.Fatalf("suggested %q", p.Suggested)
		}
	})
	t.Run("file name taken in the chosen pool", func(t *testing.T) {
		dst := fakeStore{pools: map[string]fakePool{"raspnas": nas("/mnt/raspnas", "192.168.1.96:/mnt/nvme01", map[string]string{"/mnt/raspnas/vm.qcow2": ""})}}
		p := plan(t, localPool(100<<30, map[string]string{disk: ""}), dst, domWith(fileDisk("vda", disk)), map[string]string{"vda": "raspnas"})
		if !strings.Contains(levels(p), "error") || !strings.Contains(p.Issues[len(p.Issues)-1].Msg+p.Issues[0].Msg, "already exists in raspnas") {
			t.Fatalf("issues %+v", p.Issues)
		}
	})
	t.Run("may outgrow the chosen pool: warning", func(t *testing.T) {
		p := plan(t, localPool(100<<30, map[string]string{disk: ""}), virt2, domWith(fileDisk("vda", "/var/lib/libvirt/images/vm.qcow2")), map[string]string{"vda": "default"})
		if levels(p) != "" { // same path: nothing moves, today's rules
			t.Fatalf("issues %+v", p.Issues)
		}
		small := fakeStore{pools: map[string]fakePool{"raspnas": {typ: "netfs", dir: "/mnt/raspnas", src: "192.168.1.96:/x", free: 10 << 30}}}
		p = plan(t, localPool(100<<30, map[string]string{disk: ""}), small, domWith(fileDisk("vda", disk)), map[string]string{"vda": "raspnas"})
		if levels(p) != "warn" || !strings.Contains(p.Issues[0].Msg, "can grow to 20.0 GiB") {
			t.Fatalf("issues %+v", p.Issues)
		}
	})
	t.Run("unknown pool chosen", func(t *testing.T) {
		p := plan(t, localPool(100<<30, map[string]string{disk: ""}), virt2, domWith(fileDisk("vda", disk)), map[string]string{"vda": "nope"})
		if !strings.Contains(levels(p), "error") {
			t.Fatalf("issues %+v", p.Issues)
		}
	})
	t.Run("shared disk copied off the NAS when asked", func(t *testing.T) {
		src := fakeStore{pools: map[string]fakePool{"nas": nas("/mnt/nas", "192.168.1.30:/volume1/virtdock", map[string]string{"/mnt/nas/vm.qcow2": ""})}}
		p := plan(t, src, virt2, domWith(fileDisk("vda", "/mnt/nas/vm.qcow2")), map[string]string{"vda": "raspnas"})
		if d := p.Disks[0]; d.Shared || d.TargetPath != "/mnt/raspnas/vm.qcow2" || p.Suggested != "all" {
			t.Fatalf("suggested %q, disk %+v", p.Suggested, d)
		}
	})
}
