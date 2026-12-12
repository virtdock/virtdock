package nodesetup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strings"
)

// Host runs commands on this machine. In a dry run, Run and WriteFile only
// record what they would do.
type Host struct {
	DryRun bool
	Log    io.Writer // full command output goes here; nil = discard
	// Planned is what a dry run would have done.
	Planned []string
}

func (h *Host) exec(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("no command")
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...) // #nosec G204 -- fixed commands from the plan
	// English output, which the steps parse.
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	out, err := cmd.CombinedOutput()
	if h.Log != nil {
		_, _ = fmt.Fprintf(h.Log, "$ %s\n%s", strings.Join(args, " "), out)
		if err != nil {
			_, _ = fmt.Fprintf(h.Log, "(%v)\n", err)
		}
	}
	return string(out), err
}

// Query runs a command that only reads, also in a dry run.
func (h *Host) Query(ctx context.Context, args ...string) (string, error) {
	return h.exec(ctx, args)
}

// Run runs a command that changes the machine.
func (h *Host) Run(ctx context.Context, args ...string) (string, error) {
	if h.DryRun {
		h.Planned = append(h.Planned, strings.Join(args, " "))
		return "", nil
	}
	return h.exec(ctx, args)
}

// ReadFile reads a file.
func (h *Host) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) } // #nosec G304 -- fixed paths

// WriteFile writes a file with the given permissions.
func (h *Host) WriteFile(path string, data []byte, perm fs.FileMode) error {
	if h.DryRun {
		h.Planned = append(h.Planned, fmt.Sprintf("write %s (%d bytes, mode %o)", path, len(data), perm))
		return nil
	}
	if err := os.WriteFile(path, data, perm); err != nil {
		return err
	}
	return os.Chmod(path, perm) // WriteFile keeps the mode of an existing file
}

// Exists reports whether a path exists.
func (h *Host) Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
