// Package hv defines the hypervisor driver used by nodes. The production
// implementation talks libvirt RPC (pure Go, no cgo); a mock implementation
// exists for demos and frontend development.
package hv

import (
	"context"
	"fmt"

	"github.com/virtdock/virtdock/internal/transport"
)

type HostInfo struct {
	Hostname          string `json:"hostname"`
	Model             string `json:"model"`
	Hypervisor        string `json:"hypervisor"`
	HypervisorVersion string `json:"hypervisorVersion"`
	LibvirtVersion    string `json:"libvirtVersion"`
	CPUs              int    `json:"cpus"`
	MHz               int    `json:"mhz"`
	Sockets           int    `json:"sockets"`
	Cores             int    `json:"cores"`
	Threads           int    `json:"threads"`
	MemoryBytes       uint64 `json:"memoryBytes"`
}

// HostSample holds cumulative CPU times (ns) and memory figures (bytes).
type HostSample struct {
	CPUUser, CPUKernel, CPUIdle, CPUIOWait   uint64
	MemTotal, MemFree, MemBuffers, MemCached uint64
}

type Domain struct {
	Name           string  `json:"name"`
	UUID           string  `json:"uuid"`
	ID             int     `json:"id"`
	State          string  `json:"state"`
	VCPUs          int     `json:"vcpus"`
	MemoryBytes    uint64  `json:"memoryBytes"`
	MaxMemoryBytes uint64  `json:"maxMemoryBytes"`
	CPUTime        uint64  `json:"-"`
	CPUPercent     float64 `json:"cpuPercent"`
	Persistent     bool    `json:"persistent"`
	Autostart      bool    `json:"autostart"`
	// PendingRestart is set by the node when the saved definition of a
	// running VM differs from what runs: the changes apply after a full
	// shutdown and start.
	PendingRestart bool `json:"pendingRestart,omitempty"`
}

type Event struct {
	Domain string `json:"domain"`
	Type   string `json:"type"`
	// Detail is "crashed" when a stopped VM's QEMU process crashed (and for
	// the crashed event), else empty.
	Detail string `json:"detail,omitempty"`
}

type MigrateOptions struct {
	DestURI string
	// DestSecModels are the target's security drivers (SecModels). When
	// set, security labels of other drivers are left out of the XML sent
	// along, so e.g. an AppArmor host can migrate to an SELinux host. Nil
	// means unknown: the XML goes as it is.
	DestSecModels []string
	// DestFirmware returns the firmware images the target offers for an
	// architecture and machine type (FirmwarePaths), or nil if unknown. When
	// the target lacks the VM's firmware, the XML sent along leaves the
	// paths out so the target uses its own (AdaptFirmware).
	DestFirmware   func(ctx context.Context, arch, machine string) []string
	Live           bool
	Persistent     bool
	UndefineSource bool
	// CopyStorage copies non-shared disks to the destination: "" (shared
	// storage), "all" (full copy) or "inc" (only data above a shared backing image).
	CopyStorage string
	// Progress, if set, is called about once a second while the migration
	// runs, from another goroutine.
	Progress func(MigrateProgress)
	// ColdCopy moves a shut-off domain together with its disks: the domain is
	// started paused (the guest never runs, so its disks don't change),
	// migrated with CopyStorage, and arrives paused on the destination, where
	// the caller turns it off again. If the migration fails, the source domain
	// is turned off again. Requires CopyStorage.
	ColdCopy bool
	// DiskMoves points disks (by target device) somewhere else on the
	// destination: a chosen pool, or shared storage mounted at another path.
	// libvirt creates a copied disk's file there itself, in the pool whose
	// directory it is in.
	DiskMoves map[string]DiskMove
	// CopyDisks, when set, are the only disks (by target device) copied
	// with CopyStorage; the others are on storage both hosts reach.
	CopyDisks []string
}

// MigrateProgress is a snapshot of a running migration (libvirt's job
// statistics). Byte counts cover everything sent: disks first when they are
// copied, then memory, which may take several passes while the guest keeps
// changing it.
type MigrateProgress struct {
	DataDone, DataRemaining uint64
	DiskDone, DiskTotal     uint64 // 0 when disks aren't copied
	MemDone, MemRemaining   uint64
	// MemPass is the memory pass (1 = first full copy), 0 if unknown.
	MemPass uint64
	// Speed is the current transfer rate in bytes per second.
	Speed uint64
	// DirtyRate is how fast the guest changes memory, in bytes per second.
	DirtyRate uint64
}

// Actions supported by DomainAction.
var Actions = []string{"start", "shutdown", "reboot", "forceoff", "suspend", "resume"}

type Driver interface {
	Info(ctx context.Context) (HostInfo, error)
	Sample(ctx context.Context) (HostSample, error)
	Domains(ctx context.Context) ([]Domain, error)
	DomainAction(ctx context.Context, name, action string) error
	Migrate(ctx context.Context, name string, opts MigrateOptions) error
	// Events streams domain lifecycle events until ctx ends or the
	// connection drops.
	Events(ctx context.Context) (<-chan Event, error)
	Disconnected() <-chan struct{}
	Close() error
}

// Connect opens a driver for the given transport.
func Connect(ctx context.Context, t transport.Transport) (Driver, error) {
	if t.Kind() == "mock" {
		return newMock(t.Endpoint().Host), nil
	}
	return connectLibvirt(ctx, t)
}

var stateNames = map[int]string{
	0: "nostate", 1: "running", 2: "blocked", 3: "paused",
	4: "shutdown", 5: "shutoff", 6: "crashed", 7: "pmsuspended",
}

var eventNames = map[int]string{
	0: "defined", 1: "undefined", 2: "started", 3: "suspended",
	4: "resumed", 5: "stopped", 6: "shutdown", 7: "pmsuspended", 8: "crashed",
}

func stateName(s int) string {
	if n, ok := stateNames[s]; ok {
		return n
	}
	return fmt.Sprintf("state-%d", s)
}
