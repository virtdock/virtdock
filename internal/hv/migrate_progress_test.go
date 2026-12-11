package hv

import (
	"testing"

	"github.com/digitalocean/go-libvirt"
)

func TestMigrateProgress(t *testing.T) {
	u := func(f string, v uint64) libvirt.TypedParam {
		return libvirt.TypedParam{Field: f, Value: libvirt.TypedParamValue{D: 4, I: v}}
	}
	if _, ok := migrateProgress([]libvirt.TypedParam{u("time_elapsed", 10)}); ok {
		t.Error("progress before any data is known")
	}
	p, ok := migrateProgress([]libvirt.TypedParam{
		u("data_processed", 600), u("data_remaining", 400),
		u("memory_processed", 500), u("memory_remaining", 400), u("memory_iteration", 2),
		u("memory_bps", 100), u("disk_bps", 20),
		u("memory_dirty_rate", 3), u("memory_page_size", 4096),
	})
	if !ok || p.DataDone != 600 || p.DataRemaining != 400 || p.MemPass != 2 || p.Speed != 120 || p.DirtyRate != 3*4096 {
		t.Errorf("%+v", p)
	}
}
