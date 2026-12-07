package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/virtdock/virtdock/internal/config"
)

// tlsConfig returns the server's TLS configuration, or nil for plain HTTP.
func tlsConfig(cfg *config.Config) (*tls.Config, error) {
	t := cfg.TLS
	if !t.Enabled() {
		return nil, nil
	}
	certFile, keyFile := t.CertFile, t.KeyFile
	switch {
	case certFile != "" && keyFile == "", certFile == "" && keyFile != "":
		return nil, errors.New("tls: set both certFile and keyFile")
	case certFile != "" && t.SelfSigned:
		return nil, errors.New("tls: use either certFile/keyFile or selfSigned, not both")
	case t.SelfSigned:
		dir := filepath.Join(cfg.DataDir, "tls")
		certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
		if err := ensureSelfSigned(certFile, keyFile, t.Hosts); err != nil {
			return nil, fmt.Errorf("tls: self-signed certificate: %w", err)
		}
	}
	kp := &keyPair{cert: certFile, key: keyFile}
	if _, err := kp.get(nil); err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: kp.get}, nil
}

// keyPair loads a certificate and key, and loads them again when the
// certificate file changes, so renewals (certbot, cert-manager) apply
// without a restart.
type keyPair struct {
	cert, key string

	mu      sync.Mutex
	loaded  *tls.Certificate
	modTime time.Time
	checked time.Time
}

func (k *keyPair) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.loaded != nil && time.Since(k.checked) < time.Minute {
		return k.loaded, nil
	}
	k.checked = time.Now()
	st, err := os.Stat(k.cert)
	if err != nil {
		if k.loaded != nil {
			return k.loaded, nil
		}
		return nil, fmt.Errorf("tls: %w", err)
	}
	if k.loaded != nil && st.ModTime().Equal(k.modTime) {
		return k.loaded, nil
	}
	c, err := tls.LoadX509KeyPair(k.cert, k.key)
	if err != nil {
		if k.loaded != nil {
			slog.Warn("tls: keeping the old certificate", "err", err)
			return k.loaded, nil
		}
		return nil, fmt.Errorf("tls: %w", err)
	}
	k.loaded, k.modTime = &c, st.ModTime()
	if leaf, err := x509.ParseCertificate(c.Certificate[0]); err == nil {
		sum := sha256.Sum256(leaf.Raw)
		slog.Info("tls certificate loaded", "file", k.cert, "names", leaf.DNSNames,
			"expires", leaf.NotAfter.Format(time.DateOnly), "sha256", fingerprint(sum[:]))
	}
	return k.loaded, nil
}

func fingerprint(b []byte) string {
	h := strings.ToUpper(hex.EncodeToString(b))
	var parts []string
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, ":")
}

// ensureSelfSigned creates a certificate for this host's names and
// addresses (plus extra) unless one exists.
func ensureSelfSigned(certFile, keyFile string, extra []string) error {
	if _, err := os.Stat(certFile); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(certFile), 0o700); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: firstNonEmpty(host, "virtdock"), Organization: []string{"virtdock (self-signed)"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(5, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	names := append([]string{"localhost", host}, extra...)
	if host != "" && !strings.Contains(host, ".") {
		names = append(names, host+".local")
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLinkLocalUnicast() {
				tmpl.IPAddresses = append(tmpl.IPAddresses, ipn.IP)
			}
		}
	}
	seen := map[string]bool{}
	for _, n := range names {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		if ip := net.ParseIP(n); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		return err
	}
	slog.Info("created a self-signed certificate", "file", certFile, "names", tmpl.DNSNames, "ips", len(tmpl.IPAddresses))
	return nil
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
