package hv

import (
	"context"
	"errors"
	"io"
)

// ErrUnsupported is returned by drivers that lack a capability.
var ErrUnsupported = errors.New("not supported by this node")

// The extended driver API works on libvirt XML documents. Parsing and
// generating XML happens once, in internal/virt, for every driver.

// DomainStats are cumulative counters for one domain (from
// virConnectGetAllDomainStats).
type DomainStats struct {
	Name       string
	UUID       string
	CPUTime    uint64 // ns
	MemCurrent uint64 // bytes (balloon.current)
	MemRSS     uint64 // bytes, host resident set
	MemUsable  uint64 // bytes, guest reported (needs balloon stats)
	MemAvail   uint64 // bytes, guest reported total
	BlockRd    uint64 // bytes
	BlockWr    uint64
	NetRx      uint64
	NetTx      uint64
}

type BlockInfo struct {
	Capacity   uint64 `json:"capacity"`
	Allocation uint64 `json:"allocation"`
	Physical   uint64 `json:"physical"`
}

type IfAddr struct {
	Name  string   `json:"name"`
	MAC   string   `json:"mac"`
	Addrs []string `json:"addrs"`
}

type NetworkState struct {
	XML        string
	Active     bool
	Autostart  bool
	Persistent bool
}

type Lease struct {
	MAC      string `json:"mac"`
	IP       string `json:"ip"`
	Prefix   int    `json:"prefix"`
	Hostname string `json:"hostname,omitempty"`
	Expiry   int64  `json:"expiry"`
}

type PoolState struct {
	XML        string
	Active     bool
	Autostart  bool
	Persistent bool
	Capacity   uint64
	Allocation uint64
	Available  uint64
}

type VolumeState struct {
	Name       string
	Path       string
	Type       int
	Capacity   uint64
	Allocation uint64
	XML        string
}

type SnapshotState struct {
	XML     string
	Current bool
}

// DeviceOp modifies a domain's devices; Live applies to the running VM,
// Config to the persistent definition.
type DeviceOp struct {
	Op     string // attach, detach, update
	XML    string
	Live   bool
	Config bool
}

// ExtDriver is implemented by drivers that support configuration
// management (all real drivers; the mock implements most of it).
type ExtDriver interface {
	Capabilities(ctx context.Context) (string, error)
	DomainCapabilities(ctx context.Context, arch, machine, virtType string) (string, error)
	NodeDevices(ctx context.Context) ([]string, error)
	// Sysinfo is the host's SMBIOS data as libvirt reports it (<sysinfo>):
	// BIOS, system, processors and memory modules.
	Sysinfo(ctx context.Context) (string, error)

	DomainXML(ctx context.Context, name string, inactive bool) (string, error)
	DefineDomain(ctx context.Context, xml string) error
	UndefineDomain(ctx context.Context, name string) error
	SetAutostart(ctx context.Context, name string, on bool) error
	AllDomainStats(ctx context.Context) ([]DomainStats, error)
	BlockInfo(ctx context.Context, name, target string) (BlockInfo, error)
	InterfaceAddresses(ctx context.Context, name string) ([]IfAddr, error)
	ModifyDevice(ctx context.Context, name string, op DeviceOp) error

	Snapshots(ctx context.Context, name string) ([]SnapshotState, error)
	CreateSnapshot(ctx context.Context, name, xml string) error
	RevertSnapshot(ctx context.Context, name, snap string) error
	DeleteSnapshot(ctx context.Context, name, snap string) error

	Networks(ctx context.Context) ([]NetworkState, error)
	DefineNetwork(ctx context.Context, xml string) error
	NetworkAction(ctx context.Context, name, action string) error
	NetworkLeases(ctx context.Context, name string) ([]Lease, error)

	Pools(ctx context.Context) ([]PoolState, error)
	DefinePool(ctx context.Context, xml string, build bool) error
	PoolAction(ctx context.Context, name, action string) error
	Volumes(ctx context.Context, pool string) ([]VolumeState, error)
	CreateVolume(ctx context.Context, pool, xml string) (string, error)
	// CopyVolume creates a volume in pool as a copy of the volume at from
	// (converted to the new volume's format), then grows it to the
	// capacity in xml if that's bigger. It returns the new volume's path.
	CopyVolume(ctx context.Context, pool, xml, from string) (string, error)
	DeleteVolume(ctx context.Context, pool, name string) error
	// UploadVolume streams r into an existing volume. length 0 means
	// "until EOF" (file-based pools grow as needed).
	UploadVolume(ctx context.Context, pool, name string, r io.Reader, length uint64) error
	VolumeByPath(ctx context.Context, path string) (pool, name string, err error)
}

// InterfaceLister lists the host's network interfaces (eno1, br0 ...), from
// libvirt's net_* node devices. Bridges a VM connects to must exist on
// every host it migrates to.
type InterfaceLister interface {
	HostInterfaces(ctx context.Context) ([]string, error)
}

// Ext returns the extended API of a driver, or an error if unsupported.
func Ext(d Driver) (ExtDriver, error) {
	if e, ok := d.(ExtDriver); ok {
		return e, nil
	}
	return nil, ErrUnsupported
}
