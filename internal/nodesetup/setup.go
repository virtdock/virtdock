package nodesetup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Status is how a step went.
type Status string

const (
	Done     Status = "done"      // it was done now
	Already  Status = "already"   // it was done before
	WouldDo  Status = "would do"  // a dry run: it isn't done yet
	Partly   Status = "partly"    // done, with something left for the report
	NeedsYou Status = "needs you" // only a person can do it
	Failed   Status = "failed"
)

// Result is what happened in one step.
type Result struct {
	Step   Step
	Status Status
	Err    error
}

// Execute runs the steps in order: each is checked first and only applied
// when it isn't done. A failed step doesn't stop the others; progress
// lines go to out.
func Execute(ctx context.Context, r Runner, steps []Step, dryRun bool, out io.Writer) []Result {
	res := make([]Result, 0, len(steps))
	for i, s := range steps {
		_, _ = fmt.Fprintf(out, "[%d/%d] %s ... ", i+1, len(steps), s.Title)
		start := time.Now()
		ok, err := s.Check(ctx, r)
		var st Status
		switch {
		case err == nil && ok:
			st = Already
		case dryRun:
			st = WouldDo
		default:
			err = s.Apply(ctx, r)
			switch {
			case err == nil:
				st = Done
			case errors.Is(err, errPartly):
				st = Partly
			case errors.Is(err, errNeedsYou):
				st = NeedsYou
			default:
				st = Failed
			}
		}
		res = append(res, Result{Step: s, Status: st, Err: err})
		took := ""
		if d := time.Since(start); d > 5*time.Second {
			took = fmt.Sprintf(" (%s)", d.Round(time.Second))
		}
		_, _ = fmt.Fprintf(out, "%s%s\n", st, took)
		if err != nil && st != Already {
			_, _ = fmt.Fprintf(out, "      %s\n", strings.ReplaceAll(errText(err), "\n", "\n      "))
		}
	}
	return res
}

// errText drops the internal markers from an error.
func errText(err error) string {
	s := err.Error()
	for _, p := range []string{errPartly.Error() + ": ", errNeedsYou.Error() + ": "} {
		s = strings.TrimPrefix(s, p)
	}
	return s
}

// Failures counts the steps that failed.
func Failures(res []Result) int {
	n := 0
	for _, r := range res {
		if r.Status == Failed {
			n++
		}
	}
	return n
}
