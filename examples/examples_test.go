package examples

import (
	"slices"
	"strings"
	"testing"

	"github.com/AR10129/interleave"
)

func TestPrograms(t *testing.T) {
	for _, p := range All {
		t.Run(p.ID, func(t *testing.T) {
			t.Parallel()
			for _, strategy := range []interleave.Strategy{interleave.Smart, interleave.Exhaustive} {
				r := interleave.Explore(p.Buggy.Run, interleave.Options{Strategy: strategy})
				if r.Failure == nil || r.Failure.Kind != p.Want {
					t.Errorf("%s search of the buggy version: want %s, got %s", strategy, p.Want, r)
				}
			}
			interleave.Check(t, p.Fixed.Run, interleave.Options{})
		})
	}
}

// The demo highlights lines of Source, so the two have to agree.
func TestTraceLinesFallInsideSource(t *testing.T) {
	for _, p := range All {
		v := p.Buggy
		lines := strings.Split(v.Source, "\n")
		for i, e := range interleave.Explore(v.Run, interleave.Options{}).Failure.Trace {
			if i == 0 {
				continue
			}
			n := e.Line - v.FirstLine
			if e.File != v.File || n < 0 || n >= len(lines) {
				t.Fatalf("%s step %d points to %s:%d", p.ID, i, e.File, e.Line)
			}
			if !slices.ContainsFunc([]string{"ock()", "Load", "Store", "Done", "Add", "Wait", "Send", "Recv", "Select", "Close", "Swap"},
				func(op string) bool { return strings.Contains(lines[n], op) }) {
				t.Errorf("%s step %d (%s) points to %q", p.ID, i, e.Text, lines[n])
			}
		}
	}
}
