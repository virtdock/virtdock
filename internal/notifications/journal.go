package notifications

import (
	"regexp"
	"time"
)

// JournalLine is one entry of a libvirt daemon's journal.
type JournalLine struct {
	Time    time.Time
	Unit    string
	Message string
}

// The libvirt messages that become notifications. Wording from libvirt's
// sources (checked against libvirt 12):
//
//	"Failed to autostart VM '%1$s': %2$s"            (qemu, lxc drivers)
//	"Failed to autostart storage pool '%1$s': %2$s"  (storage driver)
//
// The network driver has no such message: it only logs the underlying error,
// which doesn't name the network, so failed networks aren't recognised.
// Everything else libvirt logs stays in the Logs tab. The cause libvirt
// logs separately just before ("Cannot access storage file ...") is part of
// the autostart message, so one failure gives one notification.
var (
	vmAutostartRe   = regexp.MustCompile(`Failed to autostart VM '([^']+)': (.*)`)
	poolAutostartRe = regexp.MustCompile(`Failed to autostart storage pool '([^']+)': (.*)`)
)

// Classify turns a node's journal lines (oldest first) into the problems
// they report.
func Classify(node string, lines []JournalLine) []Input {
	var out []Input
	for _, l := range lines {
		if m := vmAutostartRe.FindStringSubmatch(l.Message); m != nil {
			out = append(out, Input{
				Kind: "vm-autostart", Severity: Error, Node: node, Subject: Subject{"vm", m[1]},
				Title: "VM " + m[1] + " didn't start at boot", Message: m[2], At: l.Time,
			})
			continue
		}
		if m := poolAutostartRe.FindStringSubmatch(l.Message); m != nil {
			out = append(out, Input{
				Kind: "pool-autostart", Severity: Error, Node: node, Subject: Subject{"pool", m[1]},
				Title: "Storage pool " + m[1] + " didn't start", Message: m[2], At: l.Time,
			})
		}
	}
	return out
}
