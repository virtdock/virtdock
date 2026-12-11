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
	free     uint64
	inactive bool
	vols     map[string]string // path → backing path
}

func (f fakeStore) Pools(context.Context) ([]hv.PoolState, error) {
	var out []hv.PoolState
	for name, p := range f.pools {
		x := fmt.Sprintf(`<pool type=%q><name>%s</name><target><path>%s</path></target></pool>`, p.typ, name, p.dir)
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
			name:          "no pool at that path on the target",
			src:           localPool(100<<30, map[string]string{disk: ""}),
			dst:           fakeStore{pools: map[string]fakePool{"other": {typ: "dir", dir: "/srv/vms", free: 100 << 30}}},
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
			p, err := planMigration(context.Background(), c.src, c.dst, c.dom)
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
		localPool(100<<30, map[string]string{disk: ""}), localPool(100<<30, nil), domWith(fileDisk("vda", disk)))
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
