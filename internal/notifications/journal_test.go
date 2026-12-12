package notifications

import (
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	at := time.Date(2026, 12, 12, 13, 1, 28, 0, time.UTC)
	line := func(msg string) JournalLine { return JournalLine{Time: at, Unit: "virtqemud.service", Message: msg} }
	cause := "Cannot access storage file '/mnt/nas/alpine.qcow2' (as uid:107, gid:107): No such file or directory"
	cases := []struct {
		name  string
		lines []JournalLine
		want  []Input
	}{
		{
			name: "virt2's boot: the cause line and the autostart line give one notification",
			lines: []JournalLine{
				line(cause),
				line("internal error: Failed to autostart VM 'alpine': " + cause),
			},
			want: []Input{{Kind: "vm-autostart", Severity: Error, Node: "virt2", Subject: Subject{"vm", "alpine"},
				Title: "VM alpine didn't start at boot", Message: cause, At: at}},
		},
		{
			name:  "pool",
			lines: []JournalLine{line("Failed to autostart storage pool 'nas': mount.nfs: Connection timed out")},
			want: []Input{{Kind: "pool-autostart", Severity: Error, Node: "virt2", Subject: Subject{"pool", "nas"},
				Title: "Storage pool nas didn't start", Message: "mount.nfs: Connection timed out", At: at}},
		},
		{name: "guest agent noise", lines: []JournalLine{line("Guest agent is not responding: QEMU guest agent is not connected")}},
		{name: "a cause line alone", lines: []JournalLine{line(cause)}},
		{name: "anything else", lines: []JournalLine{line("internal error: process exited while connecting to monitor")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Classify("virt2", c.lines)
			if len(got) != len(c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("got %+v\nwant %+v", got[i], c.want[i])
				}
			}
		})
	}
}
