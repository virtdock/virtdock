package node

import (
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
	"libvirt.org/go/libvirtxml"

	"github.com/virtdock/virtdock/internal/virt"
)

// Images (ISOs, disk images, compressed raw images) are imported into a
// storage pool through libvirt's volume upload stream, so this works over
// every transport (SSH, local, TCP) without shell access to the node.

var volNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,200}$`)

// fileBackedPools grow a volume while it is written, so the size need not
// be known upfront (needed for compressed images and unknown downloads).
var fileBackedPools = []string{"dir", "fs", "netfs"}

// Imported describes a volume created by ImportVolume.
type Imported struct {
	Pool   string `json:"pool"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Format string `json:"format"` // raw or qcow2
	ISO    bool   `json:"iso"`
	Bytes  int64  `json:"bytes"` // bytes written (after decompression)
}

// splitCompression strips a compression suffix from a file name.
func splitCompression(name string) (base, kind string) {
	for _, ext := range []string{".xz", ".gz", ".bz2", ".zst"} {
		if b, ok := strings.CutSuffix(name, ext); ok {
			return b, ext[1:]
		}
	}
	return name, ""
}

func decompressor(kind string, r io.Reader) (io.Reader, func(), error) {
	switch kind {
	case "xz":
		x, err := xz.NewReader(r)
		return x, func() {}, err
	case "gz":
		g, err := gzip.NewReader(r)
		if err != nil {
			return nil, nil, err
		}
		return g, func() { g.Close() }, nil
	case "bz2":
		return bzip2.NewReader(r), func() {}, nil
	case "zst":
		z, err := zstd.NewReader(r)
		if err != nil {
			return nil, nil, err
		}
		return z, z.Close, nil
	}
	return r, func() {}, nil
}

// fixExtension makes the file name match the content, because volumes
// cannot be renamed later and disk formats are derived from the name.
func fixExtension(name, format string) string {
	lower := strings.ToLower(name)
	switch {
	case format == "qcow2" && !strings.HasSuffix(lower, ".qcow2") && !strings.HasSuffix(lower, ".qcow"):
		for _, ext := range []string{".img", ".raw", ".bin"} {
			if strings.HasSuffix(lower, ext) {
				return name[:len(name)-len(ext)] + ".qcow2"
			}
		}
		return name + ".qcow2"
	case format == "raw" && (strings.HasSuffix(lower, ".qcow2") || strings.HasSuffix(lower, ".qcow")):
		return name[:strings.LastIndex(name, ".")] + ".img"
	}
	return name
}

type countingReader struct {
	r  io.Reader
	n  int64
	fn func(int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	k, err := c.r.Read(p)
	c.n += int64(k)
	if c.fn != nil && k > 0 {
		c.fn(c.n)
	}
	return k, err
}

// CheckImport validates a pool and file name before a (long) import starts
// and returns the final volume name (without compression suffix).
func (n *Node) CheckImport(ctx context.Context, pool, name string) (string, error) {
	base, _ := splitCompression(path.Base(name))
	if !volNameRe.MatchString(base) {
		return "", fmt.Errorf("invalid file name %q: use letters, digits, '.', '_', '+' and '-'", base)
	}
	ext, err := n.Ext()
	if err != nil {
		return "", err
	}
	pools, err := ext.Pools(ctx)
	if err != nil {
		return "", err
	}
	found := false
	for _, p := range pools {
		if pp, err := virt.ParsePool(p.XML); err == nil && pp.Name == pool {
			if !p.Active {
				return "", fmt.Errorf("storage pool %s is not active", pool)
			}
			found = true
		}
	}
	if !found {
		return "", fmt.Errorf("%w: storage pool %s", ErrNotFound, pool)
	}
	// Another node may have put the file on a shared pool since libvirt
	// last looked; without a refresh the name seems free and creating the
	// volume fails with libvirt's "target path already exists".
	_ = ext.PoolAction(ctx, pool, "refresh")
	vols, err := ext.Volumes(ctx, pool)
	if err != nil {
		return "", err
	}
	for _, v := range vols {
		for _, cand := range []string{base, fixExtension(base, "qcow2"), fixExtension(base, "raw")} {
			if v.Name == cand {
				return "", fmt.Errorf("%s already exists in %s; delete it first or choose another name", v.Name, pool)
			}
		}
	}
	return base, nil
}

// ImportVolume creates a volume in pool from r. name is the original file
// name; a compression suffix (.xz, .gz, .bz2, .zst) is decompressed on the
// fly. size is the length of r if known (-1 otherwise). progress, when set,
// receives the number of bytes read from r so far.
func (n *Node) ImportVolume(ctx context.Context, pool, name string, r io.Reader, size int64, progress func(int64)) (Imported, error) {
	base, err := n.CheckImport(ctx, pool, name)
	if err != nil {
		return Imported{}, err
	}
	_, kind := splitCompression(path.Base(name))
	ext, err := n.Ext()
	if err != nil {
		return Imported{}, err
	}
	poolType := ""
	if pools, err := ext.Pools(ctx); err == nil {
		for _, p := range pools {
			if pp, err := virt.ParsePool(p.XML); err == nil && pp.Name == pool {
				poolType = pp.Type
			}
		}
	}

	in := &countingReader{r: r, fn: progress}
	dr, closeDR, err := decompressor(kind, in)
	if err != nil {
		return Imported{}, fmt.Errorf("%s: %w", kind, err)
	}
	defer closeDR()
	out := &countingReader{r: dr}
	br := bufio.NewReaderSize(out, 64<<10)
	// Enough to see a qcow2 header and the ISO 9660 signature at 0x8001.
	head, err := br.Peek(0x8006)
	if err != nil && !errors.Is(err, io.EOF) {
		return Imported{}, fmt.Errorf("reading image: %w", err)
	}
	if len(head) == 0 {
		return Imported{}, errors.New("the file is empty")
	}
	format := "raw"
	if len(head) >= 4 && string(head[:4]) == "QFI\xfb" {
		format = "qcow2"
		if err := qcow2SelfContained(head); err != nil {
			return Imported{}, err
		}
	}
	iso := len(head) >= 0x8006 && string(head[0x8001:0x8006]) == "CD001"
	volName := fixExtension(base, format)

	var length uint64
	if kind == "" && size > 0 {
		length = uint64(size)
	}
	if length == 0 && !slices.Contains(fileBackedPools, poolType) {
		return Imported{}, fmt.Errorf("pool %s (%s) needs the image size upfront: use a directory pool, or an uncompressed file with a known size", pool, poolType)
	}

	// Created as raw (a plain file); libvirt probes the real format when
	// it refreshes the volume after the upload.
	vol := libvirtxml.StorageVolume{
		Name:       volName,
		Capacity:   &libvirtxml.StorageVolumeSize{Unit: "bytes", Value: length},
		Allocation: &libvirtxml.StorageVolumeSize{Unit: "bytes", Value: 0},
		Target:     &libvirtxml.StorageVolumeTarget{Format: &libvirtxml.StorageVolumeTargetFormat{Type: "raw"}},
	}
	vx, err := vol.Marshal()
	if err != nil {
		return Imported{}, err
	}
	volPath, err := ext.CreateVolume(ctx, pool, vx)
	if err != nil {
		return Imported{}, err
	}
	if err := ext.UploadVolume(ctx, pool, volName, br, length); err != nil {
		// Clean up the partial volume even if ctx was cancelled.
		cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_ = ext.DeleteVolume(cctx, pool, volName)
		cancel()
		if ctx.Err() != nil {
			return Imported{}, ctx.Err()
		}
		return Imported{}, fmt.Errorf("upload to %s: %w", pool, err)
	}
	_ = ext.PoolAction(ctx, pool, "refresh")
	n.bus.Log("info", n.ID(), "virtdock", fmt.Sprintf("imported %s into pool %s (%s, %s)", volName, pool, format, humanBytes(out.n)))
	return Imported{Pool: pool, Name: volName, Path: volPath, Format: format, ISO: iso, Bytes: out.n}, nil
}

// qcow2SelfContained refuses qcow2 images that pull in other files: a
// backing file or an external data file named in the header can point at
// any host file or device.
func qcow2SelfContained(h []byte) error {
	if len(h) < 104 {
		return errors.New("truncated qcow2 header")
	}
	if binary.BigEndian.Uint64(h[8:16]) != 0 {
		return errors.New("this qcow2 image has a backing file; import a standalone image (qemu-img convert -O qcow2 in.qcow2 out.qcow2)")
	}
	if binary.BigEndian.Uint32(h[4:8]) >= 3 && binary.BigEndian.Uint64(h[72:80])&(1<<2) != 0 {
		return errors.New("this qcow2 image uses an external data file; import a standalone image")
	}
	return nil
}

// humanBytes formats a byte count as "1.5 GiB". Generic so unsigned sizes
// (pool capacities) needn't be converted to int64 first.
func humanBytes[T int64 | uint64](b T) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := T(unit), 0
	for x := b / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// cgnat is 100.64.0.0/10, shared address space (Tailscale and carrier NAT
// among others): as internal as the RFC 1918 ranges.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// reserved are ranges no public download comes from: "this network",
// benchmarking, the old class E, and IPv6 prefixes that embed an IPv4
// address (NAT64, 6to4), which could lead to an internal IPv4 host.
var reserved = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"0.0.0.0/8", "198.18.0.0/15", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2002::/16"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

func isReserved(ip net.IP) bool {
	for _, n := range reserved {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// newDownloadClient makes the client for Download. It never connects to
// loopback, link-local (cloud metadata) or multicast addresses, so a URL
// cannot reach services on the virtdock host itself. allowPrivate also
// allows private network addresses (LAN mirrors) and the HTTP(S)_PROXY
// from the environment; only admins get that, since it reaches whatever
// virtdock's network can. (Through a proxy, the check below would only
// ever see the proxy's address.)
func newDownloadClient(allowPrivate bool) *http.Client {
	var proxy func(*http.Request) (*url.URL, error)
	if allowPrivate {
		proxy = http.ProxyFromEnvironment
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy: proxy,
			DialContext: (&net.Dialer{
				Timeout: 30 * time.Second,
				Control: func(_, address string, _ syscall.RawConn) error {
					host, _, err := net.SplitHostPort(address)
					if err != nil {
						return err
					}
					ip := net.ParseIP(host)
					switch {
					case ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
						ip.IsMulticast() || ip.IsUnspecified() || isReserved(ip):
						return fmt.Errorf("downloads from %s are not allowed", host)
					case !allowPrivate && (ip.IsPrivate() || cgnat.Contains(ip)):
						return fmt.Errorf("downloads from the private address %s need the admin role", host)
					}
					return nil
				},
			}).DialContext,
			TLSHandshakeTimeout:   30 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("redirect to %s is not allowed", req.URL.Scheme)
			}
			return nil
		},
	}
}

// Download fetches rawURL in a background job and imports it into pool.
// The job's Result is the new volume's path.
func (m *Manager) Download(nodeID, pool, rawURL, name string, user JobUser, allowPrivate bool) (Job, error) {
	n, err := m.Get(nodeID)
	if err != nil {
		return Job{}, err
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Job{}, fmt.Errorf("invalid URL %q: expected http(s)://…", rawURL)
	}
	if name == "" {
		name = path.Base(u.Path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	base, err := n.CheckImport(ctx, pool, name)
	cancel()
	if err != nil {
		return Job{}, err
	}
	title := fmt.Sprintf("Download %s to %s/%s", base, n.Config().Name, pool)
	return m.startJob("download", title, user, nodeID, nil, func(ctx context.Context, c *JobCtl) error {
		m.bus.Log("info", nodeID, "virtdock", fmt.Sprintf("%s: downloading %s into %s", user, u.Redacted(), pool))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "virtdock")
		resp, err := newDownloadClient(allowPrivate).Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", u.Redacted(), resp.Status)
		}
		total := resp.ContentLength
		c.Progress(0, max(total, 0))
		imp, err := n.ImportVolume(ctx, pool, name, resp.Body, total, func(done int64) { c.Progress(done, max(total, 0)) })
		if err != nil {
			return err
		}
		c.Progress(imp.Bytes, imp.Bytes)
		c.SetResult(imp.Path)
		return nil
	}), nil
}
