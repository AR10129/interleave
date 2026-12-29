package interleave

import (
	"math/bits"
	"math/rand/v2"
	"runtime"
	"time"
)

// Strategy chooses which orders to try.
type Strategy int

const (
	// Smart tries one order out of every group that must give the same result.
	// It is dynamic partial-order reduction (Flanagan and Godefroid, 2005) with
	// sleep sets.
	Smart Strategy = iota
	// Exhaustive tries every order.
	Exhaustive
	// Random picks a random goroutine at every step, MaxExecutions times.
	Random
)

func (s Strategy) String() string {
	return [...]string{"smart", "exhaustive", "random"}[s]
}

// Options controls a search. The zero value is a smart search with the default
// limits.
type Options struct {
	Strategy Strategy
	// MaxExecutions stops the search after this many executions. Default 100,000.
	MaxExecutions int
	// MaxSteps cuts off a single execution, which is how a program that never
	// ends is handled. Default 1,000.
	MaxSteps int
	// Seed drives the Random strategy.
	Seed uint64
	// IgnoreRaces treats variables as atomic instead of reporting data races.
	IgnoreRaces bool
	// CountFailures makes Exhaustive and Random carry on after a failure, to
	// learn how rare it is. Smart always stops at the first one.
	CountFailures bool
	// OnExecution, if set, is called after every execution with the order it
	// took. failure is nil if nothing went wrong.
	OnExecution func(order Schedule, failure *Failure)

	keepGoing bool       // for tests: Smart carries on as well
	observe   func(*Sim) // for tests: sees every execution that was not pruned
}

func (o Options) withDefaults() Options {
	if o.MaxExecutions == 0 {
		o.MaxExecutions = 100_000
	}
	if o.MaxSteps == 0 {
		o.MaxSteps = 1_000
	}
	return o
}

// set is a set of goroutine ids.
type set uint64

func (s set) has(g int) bool { return s&(1<<g) != 0 }
func (s set) with(g int) set { return s | 1<<g }
func (s set) first() int     { return bits.TrailingZeros64(uint64(s)) }

// node is one state on the path being explored, together with what is known
// about the choices available there.
type node struct {
	enabled set
	pending []pendingOp // each goroutine's next operation

	choice    Choice
	backtrack set // goroutines that must be tried from this state
	done      set // goroutines already tried from this state
	sleep     set // goroutines whose turn here would only repeat earlier work
}

// pendingOp is what the search remembers about an operation once the execution
// it belonged to is gone.
type pendingOp struct {
	access   []access
	outcomes int // how many results it can have here; 0 if it is blocked
}

type explorer struct {
	opts Options
	prog func(*Sim)
	path []node
	rng  *rand.Rand
	rep  Report
}

// Explore searches for an order of goroutines that makes prog fail. prog is run
// once per order, so it must not keep state between calls.
func Explore(prog func(*Sim), opts Options) Report {
	e := &explorer{opts: opts.withDefaults(), prog: prog}
	e.rng = rand.New(rand.NewPCG(e.opts.Seed, 0))
	e.rep.Strategy = opts.Strategy
	start := time.Now()
	detached(e.search)
	e.rep.Elapsed = time.Since(start)
	if f := e.rep.Failure; f != nil {
		f.Trace = Replay(prog, f.Schedule, opts).Trace
	}
	return e.rep
}

func (e *explorer) search() {
	stopAtFirst := !e.opts.CountFailures || e.opts.Strategy == Smart && !e.opts.keepGoing
	for e.rep.Executions+e.rep.Pruned < e.opts.MaxExecutions {
		e.execute()
		if e.rep.Failure != nil && stopAtFirst {
			return
		}
		if e.opts.Strategy == Random {
			e.path = e.path[:0]
			continue
		}
		if !e.nextPath() {
			e.rep.Complete = e.rep.Truncated == 0
			return
		}
	}
}

// execute runs the program once. It follows e.path, whose last choice is new,
// and then extends the path until the execution ends.
func (e *explorer) execute() {
	s := newSim(e.opts, false)
	s.start(e.prog)
	replayed := len(e.path)
	pruned := false
	for depth := 0; s.failure == nil; depth++ {
		enabled := s.enabled()
		if depth >= replayed && e.opts.Strategy == Smart {
			e.findRaces(s)
		}
		if enabled == 0 {
			s.finish()
			break
		}
		if depth == e.opts.MaxSteps {
			e.rep.Truncated++
			break
		}
		if depth >= replayed && !e.extend(s, enabled) {
			pruned = true
			break
		}
		c := e.path[depth].choice
		if !enabled.has(c.G) {
			s.setFailure(NotRepeatable, "the program behaved differently when run again in the same order; it probably depends on time, randomness, map order or state kept between runs")
			break
		}
		s.perform(c)
		e.rep.Steps++
	}
	e.rep.MaxDepth = max(e.rep.MaxDepth, len(s.steps))
	if pruned {
		e.rep.Pruned++
	} else {
		e.rep.Executions++
		if e.opts.observe != nil {
			e.opts.observe(s)
		}
		if e.opts.OnExecution != nil {
			e.opts.OnExecution(s.schedule(), s.failure)
		}
	}
	if s.failure != nil {
		e.rep.Failures++
		if e.rep.Failure == nil {
			e.rep.Failure = s.failure
			e.rep.Failure.Schedule = s.schedule()
			e.rep.Failure.Execution = e.rep.Executions + e.rep.Pruned
		}
	}
	s.shutdown()
}

// extend adds the current state to the path and makes a first choice there. It
// returns false if every possible choice is asleep: whatever this execution
// could still do has been seen before.
func (e *explorer) extend(s *Sim, enabled set) bool {
	n := node{enabled: enabled, pending: make([]pendingOp, len(s.gs))}
	for i, g := range s.gs {
		if g.state == ready {
			n.pending[i].access = g.pending.footprint()
			if enabled.has(i) {
				n.pending[i].outcomes = g.pending.outcomes()
			}
		}
	}
	last := -1
	if len(e.path) > 0 {
		p := &e.path[len(e.path)-1]
		last = p.choice.G
		if e.opts.Strategy == Smart {
			// Goroutines tried or asleep there stay asleep here unless the
			// step just taken affects what they are about to do.
			asleep := (p.sleep | p.done) &^ (1 << last)
			for q := asleep; q != 0; q &= q - 1 {
				if g := q.first(); !dependent(s.steps[len(s.steps)-1].access, p.pending[g].access) {
					n.sleep = n.sleep.with(g)
				}
			}
		}
	}
	awake := enabled &^ n.sleep
	if awake == 0 {
		return false
	}
	switch {
	case e.opts.Strategy == Random:
		skip := e.rng.IntN(bits.OnesCount64(uint64(awake)))
		for ; skip > 0; skip-- {
			awake &= awake - 1
		}
		n.choice.G = awake.first()
	case last >= 0 && awake.has(last):
		n.choice.G = last // fewer switches make a trace easier to read
	default:
		n.choice.G = awake.first()
	}
	if e.opts.Strategy == Random {
		n.choice.Alt = e.rng.IntN(n.pending[n.choice.G].outcomes)
	}
	n.backtrack = n.backtrack.with(n.choice.G)
	if e.opts.Strategy == Exhaustive {
		n.backtrack = enabled
	}
	e.path = append(e.path, n)
	return true
}

// findRaces looks at what each goroutine is about to do and finds the latest
// earlier step that it could have come before instead, with a different result.
// The state before that step then has to be explored again with another choice.
//
// Goroutines that are blocked right now matter too: the lock they wait for might
// have been theirs.
func (e *explorer) findRaces(s *Sim) {
	for _, g := range s.gs {
		if g.state != ready {
			continue
		}
		access := g.pending.footprint()
		for i := len(s.steps) - 1; i >= 0; i-- {
			st := &s.steps[i]
			if happensBefore(st, g) || neverCoenabled(g.pending.kind, st.kind) ||
				!dependent(st.access, access) {
				continue
			}
			e.reverse(s, i, g)
			break
		}
	}
}

// reverse arranges for g's pending operation to be tried before step i.
func (e *explorer) reverse(s *Sim, i int, g *goroutine) {
	n := &e.path[i]
	// Any goroutine that can move there and leads to g's operation is a way in.
	var ways set
	if n.enabled.has(g.id) {
		ways = ways.with(g.id)
	}
	for j := i + 1; j < len(s.steps); j++ {
		if st := &s.steps[j]; n.enabled.has(st.g) && happensBefore(st, g) {
			ways = ways.with(st.g)
		}
	}
	// One that is asleep will not be run from here, so it cannot be the plan.
	ways &^= n.sleep
	switch {
	case ways&n.backtrack != 0: // already planned
	case ways.has(g.id):
		n.backtrack = n.backtrack.with(g.id)
	case ways != 0:
		n.backtrack = n.backtrack.with(ways.first())
	default:
		n.backtrack = n.enabled
	}
}

// happensBefore reports whether st must come before g's next step in every
// order equivalent to this one.
func happensBefore(st *step, g *goroutine) bool { return g.order.at(st.g) >= st.epoch }

// dependent reports whether two operations might give a different result if they
// were swapped.
func dependent(a, b []access) bool {
	for _, x := range a {
		for _, y := range b {
			if x.object == y.object && !commute(x.class, y.class) {
				return true
			}
		}
	}
	return false
}

// neverCoenabled reports pairs that cannot be possible at the same moment, such
// as taking a lock and releasing it. Swapping them makes no sense, so the search
// looks further back, to the step that took the lock. Leaving a pair out of this
// list costs time but never correctness.
func neverCoenabled(next, earlier kind) bool {
	switch next {
	case opLock:
		return earlier == opUnlock
	case opRWAnnounce, opRLock:
		return earlier == opRWUnlock
	case opRWLock:
		return earlier == opRUnlock
	case opWait:
		return earlier == opDone
	}
	return false
}

// nextPath changes the deepest choice that still has an untried alternative and
// drops everything after it. It returns false when nothing is left to try.
func (e *explorer) nextPath() bool {
	for len(e.path) > 0 {
		n := &e.path[len(e.path)-1]
		if n.choice.Alt+1 < n.pending[n.choice.G].outcomes {
			n.choice.Alt++
			return true
		}
		n.done = n.done.with(n.choice.G)
		if rest := n.backtrack &^ n.done &^ n.sleep; rest != 0 {
			n.choice = Choice{G: rest.first()}
			return true
		}
		e.path = e.path[:len(e.path)-1]
	}
	return false
}

// Replay runs prog once in exactly the given order and records every step.
func Replay(prog func(*Sim), order Schedule, opts Options) (r Report) {
	detached(func() { r = replay(prog, order, opts.withDefaults()) })
	return r
}

func replay(prog func(*Sim), order Schedule, opts Options) Report {
	s := newSim(opts, true)
	s.start(prog)
	s.recordStart()
	for _, c := range order {
		if s.failure != nil {
			break
		}
		if c.G < 0 || c.G >= len(s.gs) || !s.enabled().has(c.G) || c.Alt < 0 || c.Alt >= s.gs[c.G].pending.outcomes() {
			s.setFailure(NotRepeatable, "this schedule does not fit the program")
			break
		}
		s.perform(c)
	}
	if s.failure == nil && s.enabled() == 0 {
		s.finish()
	}
	r := Report{Executions: 1, Steps: len(s.steps), MaxDepth: len(s.steps), Trace: s.events, Failure: s.failure}
	if s.failure != nil {
		r.Failures = 1
		s.failure.Schedule = s.schedule()
		s.failure.Trace = s.events
		s.failure.Execution = 1
	}
	s.shutdown()
	return r
}

// detached runs fn on a goroutine of its own. Coroutines may not be stopped from
// another goroutine if the one that made them is locked to an OS thread, which
// the caller might be.
func detached(fn func()) {
	returned := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
		returned = true
	}()
	<-done
	if !returned {
		runtime.Goexit() // the program called t.FailNow, which must end the test
	}
}
