// Package transport abstracts how virtdock reaches a node: over SSH, through a
// local unix socket, plain TCP, or a mock for demos. A transport provides a
// connection to the libvirt RPC socket and – when supported – command
// execution and interactive shells (used for logs, power actions, terminal).
package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
)

// ErrUnsupported is returned when a transport cannot provide a capability,
// e.g. Exec over a plain libvirt TCP connection.
var ErrUnsupported = errors.New("not supported by this transport")

const (
	DefaultSocket     = "/var/run/libvirt/libvirt-sock"
	ModularQEMUSocket = "/var/run/libvirt/virtqemud-sock"
)

// Shell is an interactive PTY session.
type Shell interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
}

type Transport interface {
	// Kind is "ssh", "local", "tcp" or "mock".
	Kind() string
	// DialLibvirt returns a connection speaking the libvirt RPC protocol.
	DialLibvirt(ctx context.Context) (net.Conn, error)
	// Exec runs a shell command and returns its stdout.
	Exec(ctx context.Context, cmd string) ([]byte, error)
	// Shell starts an interactive PTY session running cmd, or a login
	// shell when cmd is empty.
	Shell(ctx context.Context, cmd string, cols, rows int) (Shell, error)
	// Dial opens a TCP connection as seen from the node, e.g. to a VM's VNC
	// server on 127.0.0.1 (tunnelled through SSH for remote nodes).
	Dial(ctx context.Context, network, addr string) (net.Conn, error)
	// Endpoint describes where the node lives (for display / migration URIs).
	Endpoint() Endpoint
	Close() error
}

// Endpoint is the resolved location of a node.
type Endpoint struct {
	Kind string `json:"kind"`
	Host string `json:"host,omitempty"`
	Port string `json:"port,omitempty"`
	User string `json:"user,omitempty"`
}

// Spec is a parsed node URI.
type Spec struct {
	Kind   string // ssh, local, tcp, mock
	Host   string // host or ssh alias
	Port   string
	User   string
	Socket string // unix socket path
}

// ParseURI parses the node URI formats described in config.NodeConfig.
func ParseURI(raw string) (Spec, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "local" {
		return Spec{Kind: "local"}, nil
	}
	// Bare "user@host" or "host" means ssh.
	if !strings.Contains(raw, "://") {
		raw = "ssh://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Spec{}, err
	}
	s := Spec{Host: u.Hostname(), Port: u.Port()}
	if u.User != nil {
		s.User = u.User.Username()
	}
	if sock := u.Query().Get("socket"); sock != "" {
		s.Socket = sock
	}
	switch u.Scheme {
	case "ssh", "qemu+ssh", "qemu+libssh2", "qemu+libssh":
		s.Kind = "ssh"
	case "tcp", "qemu+tcp":
		s.Kind = "tcp"
		if s.Port == "" {
			s.Port = "16509"
		}
	case "unix", "qemu", "qemu+unix":
		s.Kind = "local"
		if u.Path != "" && u.Path != "/system" && u.Path != "/session" {
			s.Socket = u.Path
		}
	case "mock":
		s.Kind = "mock"
		if s.Host == "" {
			s.Host = strings.TrimPrefix(u.Opaque, "//")
		}
	default:
		return Spec{}, fmt.Errorf("unsupported uri scheme %q", u.Scheme)
	}
	if s.Kind != "local" && s.Host == "" {
		return Spec{}, fmt.Errorf("uri %q has no host", raw)
	}
	return s, nil
}

// MigrationURI derives the URI that another libvirt daemon would use to reach
// this endpoint for peer-to-peer migration.
func (e Endpoint) MigrationURI() (string, error) {
	switch e.Kind {
	case "ssh":
		host := e.Host
		if e.User != "" {
			host = e.User + "@" + host
		}
		if e.Port != "" && e.Port != "22" {
			host += ":" + e.Port
		}
		return "qemu+ssh://" + host + "/system", nil
	case "tcp":
		return "qemu+tcp://" + net.JoinHostPort(e.Host, e.Port) + "/system", nil
	case "mock":
		return "mock://" + e.Host, nil
	}
	return "", fmt.Errorf("cannot derive migration uri for %s node; set migrationURI in its config", e.Kind)
}
