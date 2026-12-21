package plugin

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Plugins are installed from GitHub releases. A source is written
// "github.com/<owner>/<repo>"; NormalizeSource also accepts "owner/repo" and
// repository URLs.

var sourceRe = regexp.MustCompile(`^github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// NormalizeSource turns user input into "github.com/owner/repo".
func NormalizeSource(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	if !strings.HasPrefix(s, "github.com/") && strings.Count(s, "/") == 1 {
		s = "github.com/" + s
	}
	// Drop anything after owner/repo, e.g. /releases or /tree/main.
	if parts := strings.Split(s, "/"); len(parts) > 3 {
		s = strings.Join(parts[:3], "/")
	}
	if !sourceRe.MatchString(s) {
		return "", fmt.Errorf("%q is not a GitHub repository (use owner/repo or github.com/owner/repo)", s)
	}
	return s, nil
}

// allowedSource reports whether source matches one of the patterns, where
// "github.com/owner/*" matches every repository of owner. Matching ignores
// case, as GitHub does.
func allowedSource(source string, patterns []string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(strings.ToLower(p), strings.ToLower(source)); ok {
			return true
		}
	}
	return false
}

// Release is a published plugin version.
type Release struct {
	Version     string    `json:"version"`
	Published   time.Time `json:"published,omitzero"`
	Notes       string    `json:"notes,omitempty"`
	URL         string    `json:"url,omitempty"` // release page
	assetName   string
	assetURL    string
	checksumURL string
}

type github struct {
	api    string // https://api.github.com, replaced in tests
	token  string
	client *http.Client
}

func (g *github) get(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "virtdock")
	if g.token != "" && strings.HasPrefix(url, g.api) {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusNotFound:
			return nil, fmt.Errorf("not found (does the repository exist and have a published release?)")
		case http.StatusForbidden, http.StatusTooManyRequests:
			return nil, fmt.Errorf("GitHub refused the request (%s); rate limited? Set plugins.githubToken", resp.Status)
		}
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	return resp, nil
}

// latest finds the newest release of source with a package for this
// platform.
func (g *github) latest(ctx context.Context, source string) (Release, error) {
	return g.releaseAt(ctx, source, "latest")
}

// release finds the release of source with this version (tagged
// v<version> or <version>).
func (g *github) release(ctx context.Context, source, version string) (Release, error) {
	r, err := g.releaseAt(ctx, source, "tags/v"+version)
	if err != nil {
		if r2, err2 := g.releaseAt(ctx, source, "tags/"+version); err2 == nil {
			return r2, nil
		}
	}
	return r, err
}

// releaseAt reads a release of source: "latest" or "tags/<tag>".
func (g *github) releaseAt(ctx context.Context, source, which string) (Release, error) {
	repo := strings.TrimPrefix(source, "github.com/")
	resp, err := g.get(ctx, g.api+"/repos/"+repo+"/releases/"+which, "application/vnd.github+json")
	if err != nil {
		return Release{}, fmt.Errorf("%s: %w", source, err)
	}
	defer resp.Body.Close()
	var rel struct {
		TagName     string    `json:"tag_name"`
		HTMLURL     string    `json:"html_url"`
		Body        string    `json:"body"`
		PublishedAt time.Time `json:"published_at"`
		Assets      []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return Release{}, fmt.Errorf("%s: %w", source, err)
	}
	r := Release{Version: strings.TrimPrefix(rel.TagName, "v"), Published: rel.PublishedAt, URL: rel.HTMLURL, Notes: truncate(rel.Body, 4000)}
	suffix := fmt.Sprintf("_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	for _, a := range rel.Assets {
		switch {
		case strings.HasSuffix(a.Name, suffix):
			r.assetName, r.assetURL = a.Name, a.URL
		case a.Name == "checksums.txt" || strings.HasSuffix(a.Name, "_checksums.txt"):
			r.checksumURL = a.URL
		}
	}
	if !versionRe.MatchString(r.Version) {
		return Release{}, fmt.Errorf("%s: release %q isn't a version number", source, rel.TagName)
	}
	if r.assetURL == "" {
		return Release{}, fmt.Errorf("%s %s has no package for %s/%s (an asset ending in %s)", source, r.Version, runtime.GOOS, runtime.GOARCH, suffix)
	}
	if r.checksumURL == "" {
		return Release{}, fmt.Errorf("%s %s has no checksums.txt, so the package can't be verified", source, r.Version)
	}
	return r, nil
}

// download fetches the release's package into a temporary file and checks
// it against the release's checksums. The caller removes the file.
func (g *github) download(ctx context.Context, r Release, tmpDir string, progress func(done, total int64)) (string, error) {
	want, err := g.checksum(ctx, r)
	if err != nil {
		return "", err
	}
	resp, err := g.get(ctx, r.assetURL, "application/octet-stream")
	if err != nil {
		return "", fmt.Errorf("download %s: %w", r.assetName, err)
	}
	defer resp.Body.Close()
	f, err := os.CreateTemp(tmpDir, "download-*.tar.gz")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	pr := &progressReader{r: io.LimitReader(resp.Body, maxPackageBytes), total: resp.ContentLength, fn: progress}
	_, err = io.Copy(io.MultiWriter(f, h), pr)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("download %s: %w", r.assetName, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("%s doesn't match its checksum (got %s, want %s); not installed", r.assetName, got, want)
	}
	return f.Name(), nil
}

func (g *github) checksum(ctx context.Context, r Release) (string, error) {
	resp, err := g.get(ctx, r.checksumURL, "application/octet-stream")
	if err != nil {
		return "", fmt.Errorf("download checksums: %w", err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == r.assetName && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("checksums.txt has no entry for %s", r.assetName)
}

type progressReader struct {
	r     io.Reader
	done  int64
	total int64
	fn    func(done, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if p.fn != nil && n > 0 {
		p.fn(p.done, max(p.total, 0))
	}
	return n, err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

var errBusy = errors.New("this plugin is already being installed, updated or removed")
