package nodesetup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Client talks to virtdock with a one-time setup code.
type Client struct {
	Base  string // virtdock's address, e.g. https://virtdock.lan:8080
	Token string
	// Pin is a self-signed virtdock's key (sha256//<base64>, as curl's
	// --pinnedpubkey): only that certificate is trusted.
	Pin  string
	HTTP *http.Client
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if c.Pin != "" {
		pin := c.Pin
		tr.TLSClientConfig = &tls.Config{
			// No CA signed a self-signed certificate: VerifyConnection checks
			// its key against the pin instead.
			InsecureSkipVerify: true, // #nosec G402 -- replaced by the pin check below
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 {
					return errors.New("virtdock sent no certificate")
				}
				if got := PinOf(cs.PeerCertificates[0]); got != pin {
					return fmt.Errorf("virtdock's certificate isn't the one in the setup command (%s, expected %s)", got, pin)
				}
				return nil
			},
		}
	}
	return &http.Client{Transport: tr, Timeout: 30 * time.Second}
}

// PinOf is a certificate's key as a pin.
func PinOf(c *x509.Certificate) string {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return "sha256//" + base64.StdEncoding.EncodeToString(sum[:])
}

// apiError reads virtdock's {"error": "..."} answer.
func apiError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return errors.New(e.Error)
	}
	return fmt.Errorf("virtdock answered %s: %s", resp.Status, strings.TrimSpace(string(b)))
}

// Key fetches virtdock's public SSH key.
func (c *Client) Key(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/api/node-setup/key?token="+url.QueryEscape(c.Token), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", apiError(resp)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(b))
	if !strings.HasPrefix(key, "ssh-") && !strings.HasPrefix(key, "ecdsa-") {
		return "", fmt.Errorf("virtdock sent no SSH key (got %q)", key)
	}
	return key, nil
}

// Enrollment is what the node tells virtdock.
type Enrollment struct {
	Token    string   `json:"token"`
	Name     string   `json:"name"`
	Address  string   `json:"address"`
	Port     int      `json:"port"`
	User     string   `json:"user"`
	HostKeys []string `json:"hostKeys"`
	OS       string   `json:"os,omitempty"`
}

// Enrolled is virtdock's answer.
type Enrolled struct {
	ID, Name, URI, URL string
}

// Enroll adds this machine to virtdock.
func (c *Client) Enroll(ctx context.Context, e Enrollment) (Enrolled, error) {
	e.Token = c.Token
	body, _ := json.Marshal(e)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/api/node-setup/enroll", bytes.NewReader(body))
	if err != nil {
		return Enrolled{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "virtdock-node") // virtdock's CSRF check
	resp, err := c.http().Do(req)
	if err != nil {
		return Enrolled{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return Enrolled{}, apiError(resp)
	}
	var out struct {
		ID, Name, URI, URL string
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Enrolled{}, err
	}
	return Enrolled(out), nil
}

// LocalAddress is this machine's address on the way to virtdock: the one
// virtdock will connect back to.
func LocalAddress(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	conn, err := net.DialTimeout("udp", net.JoinHostPort(u.Hostname(), port), 5*time.Second) // UDP: picks the route, sends nothing
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	return conn.LocalAddr().(*net.UDPAddr).IP.String(), nil
}

// HostKeys reads the SSH server's public host keys, as "type base64".
func HostKeys(dir string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "ssh_host_*_key.pub"))
	var keys []string
	for _, f := range files {
		b, err := os.ReadFile(f) // #nosec G304 -- /etc/ssh
		if err != nil {
			continue
		}
		if k := keyBody(strings.TrimSpace(string(b))); strings.Contains(k, " ") {
			keys = append(keys, k)
		}
	}
	return keys
}

// SSHPort is the port sshd listens on, from sshd_config (22 if unset).
func SSHPort(config string) int {
	for l := range strings.SplitSeq(config, "\n") {
		f := strings.Fields(l)
		if len(f) >= 2 && strings.EqualFold(f[0], "Port") {
			var p int
			if _, err := fmt.Sscan(f[1], &p); err == nil && p > 0 && p < 65536 {
				return p
			}
		}
	}
	return 22
}
