package plugin

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// A plugin package is a .tar.gz with plugin.json at its root:
//
//	plugin.json      the PackageManifest
//	ui/index.js      the UI module (optional), see UIManifest
//	bin/<name>       the backend, a static Linux binary (optional)
//
// Releases put one package per platform on GitHub, named
// <anything>_<os>_<arch>.tar.gz, plus a checksums.txt (sha256sum format).

// ManifestFile is the name of the manifest at the root of a package.
const ManifestFile = "plugin.json"

// PackageManifest describes a plugin package.
type PackageManifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	// MinVirtdock is the oldest virtdock version the plugin works with.
	MinVirtdock string `json:"minVirtdock,omitempty"`
	// Backend is the process virtdock runs for the plugin. Optional: a
	// plugin can be UI only.
	Backend *Backend    `json:"backend,omitempty"`
	UI      *UIManifest `json:"ui,omitempty"`
}

type Backend struct {
	// Command is the executable, relative to the package root. {os} and
	// {arch} are replaced with the platform (e.g. linux, amd64).
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// UIManifest declares what a plugin adds to the web UI. The module is an ES
// module whose default export has mount(target, ctx); see docs/plugins.md.
type UIManifest struct {
	// Module is the ES module, relative to the package root.
	Module string `json:"module"`
	// Styles are CSS files loaded with the module.
	Styles   []string    `json:"styles,omitempty"`
	Nav      []UINav     `json:"nav,omitempty"`
	Pages    []UIPage    `json:"pages,omitempty"`
	NodeTabs []UINodeTab `json:"nodeTabs,omitempty"`
	Widgets  []UIWidget  `json:"widgets,omitempty"`
}

// Role is the least role that sees a UI contribution ("viewer" when empty).
type UINav struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Path is a page path of this plugin (served at /plugins/<path>), or an
	// absolute URL path.
	Path  string `json:"path"`
	Icon  string `json:"icon,omitempty"`
	Order int    `json:"order,omitempty"`
	Role  string `json:"role,omitempty"`
}

type UIPage struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	Role  string `json:"role,omitempty"`
}

type UINodeTab struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Icon  string `json:"icon,omitempty"`
	Order int    `json:"order,omitempty"`
	Role  string `json:"role,omitempty"`
}

type UIWidget struct {
	ID    string `json:"id"`
	Size  string `json:"size,omitempty"`
	Order int    `json:"order,omitempty"`
	Role  string `json:"role,omitempty"`
}

var (
	idRe      = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)
	versionRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
	// Names used by virtdock's own /api/plugins/... routes.
	reservedIDs = map[string]bool{"catalog": true, "installed": true, "install": true, "update": true,
		"remove": true, "check": true, "core": true}
)

// ValidID reports whether id can name a plugin.
func ValidID(id string) bool { return idRe.MatchString(id) && !reservedIDs[id] }

func (m *PackageManifest) validate() error {
	if !ValidID(m.ID) {
		return fmt.Errorf("invalid plugin id %q (lowercase letters, digits and dashes)", m.ID)
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	if !versionRe.MatchString(m.Version) {
		return fmt.Errorf("invalid version %q (want semantic versioning, e.g. 1.2.3)", m.Version)
	}
	m.Version = strings.TrimPrefix(m.Version, "v")
	if m.Backend != nil && !relPath(m.Backend.Command) {
		return fmt.Errorf("backend.command must be a path inside the package")
	}
	if m.UI != nil {
		if !relPath(m.UI.Module) {
			return fmt.Errorf("ui.module must be a path inside the package")
		}
		for _, s := range m.UI.Styles {
			if !relPath(s) {
				return fmt.Errorf("ui.styles must be paths inside the package")
			}
		}
		for _, p := range m.UI.Pages {
			if p.Path == "" || strings.Contains(p.Path, "..") || strings.HasPrefix(p.Path, "/") {
				return fmt.Errorf("invalid page path %q", p.Path)
			}
		}
	}
	return nil
}

// relPath reports whether p is a clean relative path that stays inside
// its root.
func relPath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return false
	}
	c := path.Clean(p)
	return c == p && c != ".." && !strings.HasPrefix(c, "../")
}

// readManifest loads and validates dir/plugin.json.
func readManifest(dir string) (PackageManifest, error) {
	var m PackageManifest
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile)) // #nosec G304 -- inside the plugin directory
	if err != nil {
		return m, fmt.Errorf("read %s: %w", ManifestFile, err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("parse %s: %w", ManifestFile, err)
	}
	return m, m.validate()
}

// commandPath resolves the backend executable inside dir.
func (m *PackageManifest) commandPath(dir string) string {
	c := strings.NewReplacer("{os}", runtime.GOOS, "{arch}", runtime.GOARCH).Replace(m.Backend.Command)
	return filepath.Join(dir, filepath.FromSlash(c))
}

// Limits for unpacking, so a broken or hostile package can't fill the disk.
const (
	maxPackageFiles = 2000
	maxPackageBytes = 512 << 20
)

// extract unpacks a .tar.gz into dir, which must not exist yet. Only
// regular files and directories are accepted, and every path must stay
// inside dir.
func extract(r io.Reader, dir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("not a .tar.gz: %w", err)
	}
	defer gz.Close()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	var files int
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(path.Clean(strings.TrimPrefix(h.Name, "./")), "./")
		if name == "." || name == "" {
			continue
		}
		if !relPath(name) {
			return fmt.Errorf("unsafe path in package: %q", h.Name)
		}
		dst := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			files++
			total += h.Size
			if files > maxPackageFiles || total > maxPackageBytes {
				return fmt.Errorf("package too large")
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
				return err
			}
			mode := os.FileMode(0o640)
			if h.Mode&0o111 != 0 {
				mode = 0o750
			}
			f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // #nosec G304 -- dst checked by relPath
			if err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(tr, h.Size))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported entry in package: %q (only files and directories)", h.Name)
		}
	}
}

// compareVersions compares two semantic versions: -1 if a < b, 0 if equal,
// 1 if a > b. A pre-release sorts before its release.
func compareVersions(a, b string) int {
	pa, prea := splitVersion(a)
	pb, preb := splitVersion(b)
	for i := range 3 {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case prea == preb:
		return 0
	case prea == "":
		return 1
	case preb == "":
		return -1
	case prea < preb:
		return -1
	}
	return 1
}

func splitVersion(v string) ([3]int, string) {
	v = strings.TrimPrefix(v, "v")
	v, _, _ = strings.Cut(v, "+")
	core, pre, _ := strings.Cut(v, "-")
	var out [3]int
	for i, p := range strings.SplitN(core, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out, pre
}
