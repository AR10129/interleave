package interleave

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// FailureKind says what went wrong.
type FailureKind string

const (
	Deadlock      FailureKind = "deadlock"
	Stuck         FailureKind = "stuck goroutine"
	DataRace      FailureKind = "data race"
	BrokenRule    FailureKind = "broken rule"
	Panic         FailureKind = "panic"
	Misuse        FailureKind = "misuse"
	NotRepeatable FailureKind = "not repeatable"
)

// Choice is one scheduling decision: goroutine G takes a step, using outcome Alt
// if its select has several ready cases.
type Choice struct{ G, Alt int }

// Schedule is the order in which goroutines took their steps. It is all that is
// needed to reproduce an execution.
type Schedule []Choice

// String gives the form ParseSchedule reads: goroutine numbers separated by
// commas, with ":n" after those that took a select case other than the first.
func (o Schedule) String() string {
	parts := make([]string, len(o))
	for i, c := range o {
		parts[i] = strconv.Itoa(c.G)
		if c.Alt > 0 {
			parts[i] += ":" + strconv.Itoa(c.Alt)
		}
	}
	return strings.Join(parts, ",")
}

// ParseSchedule reads a schedule printed by an earlier run.
func ParseSchedule(text string) (Schedule, error) {
	if text == "" {
		return nil, nil
	}
	var o Schedule
	for _, part := range strings.Split(text, ",") {
		g, alt, hasAlt := strings.Cut(strings.TrimSpace(part), ":")
		var c Choice
		var err error
		if c.G, err = strconv.Atoi(g); err == nil && hasAlt {
			c.Alt, err = strconv.Atoi(alt)
		}
		if err != nil || c.G < 0 || c.Alt < 0 {
			return nil, fmt.Errorf("interleave: bad schedule entry %q", part)
		}
		o = append(o, c)
	}
	return o, nil
}

// Failure is a bug together with the order that causes it.
type Failure struct {
	Kind      FailureKind
	Message   string
	Goroutine string // who hit it; empty for a deadlock or stuck goroutines
	Schedule  Schedule
	Execution int     // which execution found it, counting from 1
	Steps     []int   // for a data race, the two accesses, as indexes into Trace
	Trace     []Event // Trace[0] is the state before the first step
}

// Event is one step of a recorded execution and the state right after it.
type Event struct {
	G          int
	Goroutine  string
	Text       string
	File       string
	Line       int
	Goroutines []GoroutineState
	Objects    []ObjectState
}

// GoroutineState describes a goroutine between steps. File and Line are where it
// stands.
type GoroutineState struct {
	Name   string
	Status string // ready, blocked, failed or done
	Next   string // the operation it is about to do or is blocked on
	File   string
	Line   int
}

// ObjectState describes a shared object between steps.
type ObjectState struct{ Kind, Name, Value string }

// Report is the result of a search.
type Report struct {
	Strategy   Strategy
	Executions int  // orders run to the end
	Pruned     int  // orders abandoned part way because they repeated earlier ones
	Steps      int  // operations performed in total
	MaxDepth   int  // steps in the longest execution
	Truncated  int  // executions cut off at MaxSteps
	Complete   bool // every order was covered, so no failure means there is none
	Failures   int  // more than one only with CountFailures
	Failure    *Failure
	Elapsed    time.Duration
	Trace      []Event // filled in by Replay
}

func (r Report) String() string {
	var b strings.Builder
	switch {
	case r.Failure != nil:
		b.WriteString(r.Failure.String())
	case r.Complete:
		fmt.Fprintf(&b, "no failure in any order (%s search, %d executions)\n", r.Strategy, r.Executions)
	default:
		fmt.Fprintf(&b, "no failure found, but not every order was tried (%s search, %d executions)\n", r.Strategy, r.Executions)
	}
	return b.String()
}

func (f *Failure) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\nfound in execution %d\n", f.Kind, f.Message, f.Execution)
	width := 0
	for _, e := range f.Trace {
		width = max(width, len(e.Goroutine))
	}
	for i, e := range f.Trace {
		if i == 0 {
			continue
		}
		mark := " "
		if slices.Contains(f.Steps, i) {
			mark = "*"
		}
		fmt.Fprintf(&b, "%s%4d  %-*s  %s", mark, i, width, e.Goroutine, e.Text)
		if e.Line > 0 {
			fmt.Fprintf(&b, "  (%s:%d)", e.File, e.Line)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "schedule: %s\n", f.Schedule)
	return b.String()
}

// TB is the part of testing.TB that Check uses.
type TB interface {
	Helper()
	Logf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// Check explores prog and fails the test if any order breaks it, printing the
// order. It also fails if the limits were reached first, because then the
// program has not been shown to be correct.
func Check(t TB, prog func(*Sim), opts Options) {
	t.Helper()
	r := Explore(prog, opts)
	if r.Failure != nil {
		t.Fatalf("%s", r)
	}
	if !r.Complete && opts.Strategy != Random {
		t.Fatalf("%sraise MaxExecutions or MaxSteps, or make the program under test smaller", r)
	}
	t.Logf("%s", r)
}
