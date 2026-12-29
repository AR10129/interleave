// Package interleave finds the order of goroutines that breaks a concurrent
// program, and replays it.
//
// A program under test uses this package's goroutines, mutexes, channels, wait
// groups and variables. Only one goroutine ever runs at a time, and each one
// stops just before every operation on shared state. At each stop the search
// chooses who goes next, so an execution is fully described by a list of
// choices, and that list can be played back exactly.
package interleave

import (
	"fmt"
	"runtime"
	"strings"
)

// maxGoroutines is the width of the bit sets the search uses.
const maxGoroutines = 64

// Sim is one controlled execution. The program under test receives it and
// creates its goroutines and shared objects from it.
//
// Everything shared between goroutines must be one of this package's objects:
// Interleave cannot see an ordinary captured variable being written, a raw go
// statement, the clock or a random number.
type Sim struct {
	gs      []*goroutine
	objects []*object
	cur     *goroutine
	woken   []*goroutine // goroutines to advance to their next operation
	aborted bool
	failure *Failure

	steps []step

	ignoreRaces bool
	recording   bool
	note        string
	events      []Event
}

type gstate int

const (
	running gstate = iota
	ready          // stopped before pending, which may or may not be enabled
	waiting        // inside a channel operation, until another goroutine completes it
	done
)

type goroutine struct {
	id      int
	name    string
	state   gstate
	next    func()      // runs it until it stops again
	stop    func()      // unwinds it
	yield   func() bool // stops it, from inside
	pending *op
	waitFor string // what a waiting goroutine waits for
	line    int
	file    string

	order clock // every dependent step: used by the search
	sync  clock // only real synchronisation: used by the race detector
}

// class says how an operation uses an object. Two operations on one object
// commute only if both have the same class and that class is not exclusive.
type class int

const (
	exclusive class = iota // commutes with nothing
	reading                // loads, WaitGroup.Wait
	sharing                // RLock, and RUnlock of a lock the goroutine took itself
	finishing              // WaitGroup.Done
	numClasses
)

func commute(a, b class) bool { return a == b && a != exclusive }

type access struct {
	object int
	class  class
}

type kind int

const (
	opOther kind = iota
	opLock
	opUnlock
	opRWAnnounce
	opRWLock
	opRWUnlock
	opRLock
	opRUnlock
	opWait
	opDone
)

// op is an operation a goroutine is about to perform.
type op struct {
	kind    kind
	access  []access
	extra   func() []access // more objects it would touch in the current state
	desc    string
	enabled func() bool // nil: always
	alts    func() int  // nil: one outcome. More than one for a select with several ready cases.
	run     func(alt int)
}

// footprint is everything the operation would touch if it ran now. It must be the
// same whether the operation is still pending or is being performed, or the
// search would think two steps depend on each other in one order only.
func (o *op) footprint() []access {
	if o.extra == nil {
		return o.access
	}
	return append(o.access[:len(o.access):len(o.access)], o.extra()...)
}

func (o *op) isEnabled() bool { return o.enabled == nil || o.enabled() }

func (o *op) outcomes() int {
	if o.alts == nil {
		return 1
	}
	return o.alts()
}

// step is an operation that has been performed.
type step struct {
	g      int
	alt    int
	kind   kind
	access []access
	epoch  uint32 // this is goroutine g's epoch-th step
	order  clock
}

// object is the part of a shared object the scheduler knows about.
type object struct {
	id    int
	kind  string
	name  string
	order [numClasses]clock
	value func() string
}

func (s *Sim) newObject(kind, name string, value func() string) *object {
	o := &object{id: len(s.objects), kind: kind, name: name, value: value}
	s.objects = append(s.objects, o)
	return o
}

func newSim(opts Options, recording bool) *Sim {
	return &Sim{ignoreRaces: opts.IgnoreRaces, recording: recording}
}

// Go starts fn as a new goroutine. The name appears in traces.
func (s *Sim) Go(name string, fn func()) {
	if s.aborted {
		s.halt()
	}
	if len(s.gs) == maxGoroutines {
		s.fail(Misuse, "more than %d goroutines", maxGoroutines)
	}
	g := &goroutine{id: len(s.gs), name: name}
	if parent := s.cur; parent != nil {
		g.order = parent.order.clone()
		g.sync = parent.sync.clone()
	}
	if s.recording {
		g.file, g.line = caller()
	}
	s.gs = append(s.gs, g)
	s.woken = append(s.woken, g)
	g.next, g.stop = newCoroutine(func(yield func() bool) {
		defer func() {
			if p := recover(); p != nil && !s.aborted {
				if p, ok := p.(blockedForever); ok {
					s.setFailure(Stuck, g.name+" waits for ever: "+string(p))
				} else {
					s.setFailure(Panic, fmt.Sprintf("%s panicked: %v", g.name, p))
				}
			}
			g.state = done
			g.pending = nil
		}()
		g.yield = yield
		fn()
	})
}

// Assert ends the execution with a broken rule unless cond holds.
func (s *Sim) Assert(cond bool, format string, args ...any) {
	if !cond {
		s.fail(BrokenRule, format, args...)
	}
}

func (s *Sim) fail(k FailureKind, format string, args ...any) {
	s.setFailure(k, fmt.Sprintf(format, args...))
	s.halt()
}

// halt ends the calling goroutine because the execution is over. It gives
// control back first, so that the goroutine unwinds in shutdown. Unlike a panic,
// Goexit cannot be recovered, so a program that recovers in a loop still ends.
func (s *Sim) halt() {
	s.cur.yield()
	runtime.Goexit()
}

func (s *Sim) setFailure(k FailureKind, msg string) {
	if s.failure == nil && !s.aborted {
		s.failure = &Failure{Kind: k, Message: msg}
		if s.cur != nil {
			s.failure.Goroutine = s.cur.name
		}
	}
	s.aborted = true
}

// do stops the calling goroutine before o. It returns after the scheduler has
// picked this goroutine and o has run.
func (s *Sim) do(o *op) {
	if s.aborted {
		s.halt()
	}
	g := s.cur
	g.pending = o
	g.state = ready
	if s.recording {
		g.file, g.line = caller()
	}
	alt := s.pause(g)
	g.pending = nil
	o.run(alt)
}

// pause gives control to the scheduler until it resumes g.
func (s *Sim) pause(g *goroutine) (alt int) {
	if !g.yield() {
		runtime.Goexit()
	}
	if n := len(s.steps); n > 0 {
		alt = s.steps[n-1].alt
	}
	return alt
}

func (s *Sim) resume(g *goroutine) {
	s.cur = g
	g.state = running
	g.next()
}

// settle runs every new or woken goroutine up to its next operation. Nothing
// they do on the way is visible to others, so the order here is irrelevant.
func (s *Sim) settle() {
	for len(s.woken) > 0 && !s.aborted {
		g := s.woken[0]
		s.woken = s.woken[1:]
		s.resume(g)
	}
}

func (s *Sim) start(prog func(*Sim)) {
	s.Go("main", func() { prog(s) })
	s.settle()
}

// perform lets goroutine c.G carry out its pending operation and run on to the
// next one.
func (s *Sim) perform(c Choice) {
	g := s.gs[c.G]
	o := g.pending
	epoch := g.order.tick(g.id)
	g.sync.tick(g.id)
	touched := o.footprint()
	for _, a := range touched {
		for other, when := range s.objects[a.object].order {
			if !commute(a.class, class(other)) {
				g.order.join(when)
			}
		}
	}
	s.steps = append(s.steps, step{g: g.id, alt: c.Alt, kind: o.kind, access: touched, epoch: epoch})
	s.note = o.desc
	file, line := g.file, g.line

	s.resume(g)

	st := &s.steps[len(s.steps)-1]
	st.order = g.order.clone()
	for _, a := range touched {
		s.objects[a.object].order[a.class].join(st.order)
	}
	for _, w := range s.woken {
		w.order.join(st.order)
	}
	s.settle()
	if s.recording {
		s.record(g, file, line)
	}
}

// notef describes the current step in the trace.
func (s *Sim) notef(format string, args ...any) {
	if s.recording {
		s.note = fmt.Sprintf(format, args...)
	}
}

// enabled returns the goroutines that can take a step now.
func (s *Sim) enabled() set {
	var e set
	for _, g := range s.gs {
		if g.state == ready && g.pending.isEnabled() {
			e = e.with(g.id)
		}
	}
	return e
}

// finish judges an execution in which no goroutine can move.
func (s *Sim) finish() {
	var stuck []string
	for _, g := range s.gs {
		if g.state != done {
			stuck = append(stuck, g.name+" is waiting to "+g.blockedOn())
		}
	}
	if len(stuck) == 0 {
		return
	}
	s.cur = nil
	if s.gs[0].state != done {
		s.setFailure(Deadlock, "nobody can move: "+strings.Join(stuck, "; "))
	} else {
		s.setFailure(Stuck, "main finished but left goroutines behind: "+strings.Join(stuck, "; "))
	}
}

func (g *goroutine) blockedOn() string {
	if g.pending != nil {
		return g.pending.desc
	}
	return g.waitFor
}

// shutdown unwinds every goroutine that is still parked.
func (s *Sim) shutdown() {
	s.aborted = true
	for _, g := range s.gs {
		if g.state != done {
			s.cur = g
			g.stop()
		}
	}
}

func (s *Sim) schedule() Schedule {
	order := make(Schedule, len(s.steps))
	for i, st := range s.steps {
		order[i] = Choice{st.g, st.alt}
	}
	return order
}

func (s *Sim) record(g *goroutine, file string, line int) {
	e := Event{G: g.id, Goroutine: g.name, Text: s.note, File: file, Line: line}
	e.snapshot(s)
	s.events = append(s.events, e)
}

// recordStart records the state before the first step.
func (s *Sim) recordStart() {
	e := Event{Goroutine: "main", Text: "starts"}
	e.snapshot(s)
	s.events = append(s.events, e)
}

func (e *Event) snapshot(s *Sim) {
	for _, g := range s.gs {
		st := GoroutineState{Name: g.name, File: g.file, Line: g.line}
		switch {
		case s.failure != nil && s.failure.Goroutine == g.name:
			st.Status = "failed"
		case g.state == done:
			st.Status = "done"
		case g.state == waiting || g.pending != nil && !g.pending.isEnabled():
			st.Status, st.Next = "blocked", g.blockedOn()
		case g.pending != nil:
			st.Status, st.Next = "ready", g.pending.desc
		default:
			st.Status = "ready"
		}
		e.Goroutines = append(e.Goroutines, st)
	}
	for _, o := range s.objects {
		e.Objects = append(e.Objects, ObjectState{Kind: o.kind, Name: o.name, Value: o.value()})
	}
}

// caller finds the line of the program under test that called into this package.
func caller() (string, int) {
	var pcs [16]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		f, more := frames.Next()
		if !strings.HasPrefix(f.Function, enginePrefix) {
			return f.File[strings.LastIndexAny(f.File, `/\`)+1:], f.Line
		}
		if !more {
			return "", 0
		}
	}
}

// enginePrefix is this package's import path followed by a dot.
var enginePrefix = func() string {
	pc, _, _, _ := runtime.Caller(0)
	name := runtime.FuncForPC(pc).Name()
	slash := strings.LastIndex(name, "/") + 1
	return name[:slash+strings.Index(name[slash:], ".")+1]
}()
