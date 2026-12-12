package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/virtdock/virtdock/internal/events"
	"github.com/virtdock/virtdock/internal/transport"
)

// Host level information libvirt does not provide (load, uptime, network
// throughput) is read from /proc through the transport's Exec.

type procStats struct {
	load   [3]float64
	uptime float64
	rx, tx uint64
}

const procCmd = "cat /proc/loadavg /proc/uptime /proc/net/dev"

func readProcStats(ctx context.Context, t transport.Transport) (*procStats, error) {
	out, err := t.Exec(ctx, procCmd)
	if err != nil {
		return nil, err
	}
	return parseProcStats(out)
}

func parseProcStats(out []byte) (*procStats, error) {
	ps := &procStats{}
	lines := strings.Split(string(out), "\n")
	if len(lines) < 2 {
		return nil, fmt.Errorf("unexpected proc output")
	}
	f := strings.Fields(lines[0])
	for i := 0; i < 3 && i < len(f); i++ {
		ps.load[i], _ = strconv.ParseFloat(f[i], 64)
	}
	if f := strings.Fields(lines[1]); len(f) > 0 {
		ps.uptime, _ = strconv.ParseFloat(f[0], 64)
	}
	// Count physical-looking interfaces only, to avoid double counting
	// bridges, taps and VM interfaces. Fall back to everything but lo.
	var physRx, physTx, allRx, allTx uint64
	for _, l := range lines[2:] {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fs := strings.Fields(rest)
		if name == "lo" || len(fs) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(fs[0], 10, 64)
		tx, _ := strconv.ParseUint(fs[8], 10, 64)
		allRx, allTx = allRx+rx, allTx+tx
		for _, p := range []string{"en", "eth", "wl"} {
			if strings.HasPrefix(name, p) {
				physRx, physTx = physRx+rx, physTx+tx
				break
			}
		}
	}
	if physRx+physTx > 0 {
		ps.rx, ps.tx = physRx, physTx
	} else {
		ps.rx, ps.tx = allRx, allTx
	}
	return ps, nil
}

// LogQuery selects journal entries.
type LogQuery struct {
	Lines    int
	Priority int // 0..7, entries at this level or more severe; -1 = all
	Unit     string
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9@._:-]+$`)

// Logs reads the systemd journal of the node, newest first.
// BIOSFromDMI reads the BIOS vendor, version and date from sysfs, which
// every user may read. It fills in for hosts whose libvirt sysinfo has no
// <bios> section.
func (n *Node) BIOSFromDMI(ctx context.Context) (vendor, version, date string, err error) {
	if !n.capabilities().Exec {
		return "", "", "", errors.New("this node doesn't run commands")
	}
	out, err := n.t.Exec(ctx, "cat /sys/class/dmi/id/bios_vendor /sys/class/dmi/id/bios_version /sys/class/dmi/id/bios_date")
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 {
		if err == nil {
			err = errors.New("unexpected output")
		}
		return "", "", "", err
	}
	return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), strings.TrimSpace(lines[2]), nil
}

func (n *Node) Logs(ctx context.Context, q LogQuery) ([]events.Entry, error) {
	if q.Lines <= 0 || q.Lines > 1000 {
		q.Lines = 100
	}
	cmd := fmt.Sprintf("journalctl --no-pager -q -o json -n %d", q.Lines)
	if q.Priority >= 0 && q.Priority <= 7 {
		cmd += fmt.Sprintf(" -p %d", q.Priority)
	}
	if q.Unit != "" {
		if !unitRe.MatchString(q.Unit) {
			return nil, fmt.Errorf("invalid unit name")
		}
		cmd += " -u " + q.Unit
	}
	out, err := n.t.Exec(ctx, cmd)
	if err != nil && len(out) == 0 {
		return nil, err
	}
	var res []events.Entry
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var raw map[string]json.RawMessage
		if json.Unmarshal(sc.Bytes(), &raw) != nil {
			continue
		}
		e := events.Entry{Node: n.cfg.ID, Source: jstr(raw["SYSLOG_IDENTIFIER"]), Message: jstr(raw["MESSAGE"])}
		if e.Source == "" {
			e.Source = jstr(raw["_COMM"])
		}
		if us, err := strconv.ParseInt(jstr(raw["__REALTIME_TIMESTAMP"]), 10, 64); err == nil {
			e.Time = time.UnixMicro(us)
		}
		prio, _ := strconv.Atoi(jstr(raw["PRIORITY"]))
		e.Level = levelFromPriority(prio)
		res = append(res, e)
	}
	// journalctl prints oldest first.
	for i, j := 0, len(res)-1; i < j; i, j = i+1, j-1 {
		res[i], res[j] = res[j], res[i]
	}
	return res, nil
}

// jstr decodes a journal field which is a string, or an array of bytes for
// binary/non-UTF8 content.
func jstr(m json.RawMessage) string {
	if len(m) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(m, &s) == nil {
		return s
	}
	var b []byte
	var ints []int
	if json.Unmarshal(m, &ints) == nil {
		for _, i := range ints {
			if i >= 0 && i <= 255 {
				b = append(b, byte(i)) // #nosec G115 -- range checked
			}
		}
		return string(b)
	}
	return string(m)
}

func levelFromPriority(p int) string {
	switch {
	case p <= 3:
		return "error"
	case p == 4:
		return "warn"
	case p == 7:
		return "debug"
	}
	return "info"
}

// Exec runs a shell command on the host as the node's SSH user (or the user
// running virtdock, for a local node) and returns its standard output. It is
// only offered to plugins, which run with virtdock's own access anyway.
func (n *Node) Exec(ctx context.Context, cmd string) ([]byte, error) {
	if !n.capabilities().Exec {
		return nil, fmt.Errorf("%s can't run commands (its transport has no shell)", n.cfg.Name)
	}
	return n.t.Exec(ctx, cmd)
}

// Power reboots or powers off the host itself.
func (n *Node) Power(ctx context.Context, action string) error {
	if action != "reboot" && action != "poweroff" {
		return fmt.Errorf("unknown power action %q", action)
	}
	cmd := fmt.Sprintf(`if [ "$(id -u)" = 0 ]; then systemctl %[1]s; else sudo -n systemctl %[1]s; fi`, action)
	_, err := n.t.Exec(ctx, cmd)
	if err != nil {
		return fmt.Errorf("%s failed (the ssh user needs root or passwordless sudo for systemctl): %w", action, err)
	}
	n.expectDowntime(plannedDowntime)
	n.bus.Log("warn", n.cfg.ID, "virtdock", fmt.Sprintf("%s requested for %s", action, n.cfg.Name))
	return nil
}

// Shell opens an interactive terminal on the node.
func (n *Node) Shell(ctx context.Context, cols, rows int) (transport.Shell, error) {
	return n.t.Shell(ctx, "", cols, rows)
}
