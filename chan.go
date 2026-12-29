package interleave

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// Chan behaves like a Go channel and follows the runtime's rules: an operation
// that cannot finish joins a first-come first-served queue on the channel, and
// the goroutine that later completes it wakes it up.
//
// Joining the queue is a step of its own that is always possible. That keeps
// "can this goroutine move?" a question about the channel alone, never about
// what another goroutine is about to do, which the search relies on.
type Chan[E any] struct {
	s      *Sim
	obj    *object
	cap    int
	buf    []message[E]
	sendq  []*waiter[E]
	recvq  []*waiter[E]
	closed bool

	closedAt clock
	sent     int
	received []clock // when each receive happened: the k-th one frees room for send k+cap
}

type message[E any] struct {
	value E
	sent  clock
}

// waiter is one goroutine's place in one channel's queue.
type waiter[E any] struct {
	wait  *selection
	index int
	value E
	ok    bool
}

// selection is a blocked channel operation. Plain sends and receives are
// selections with a single case.
type selection struct {
	g          *goroutine
	cases      []Case
	fired      int
	closedSend bool
}

// NewChan makes a channel. A capacity of zero makes it unbuffered.
func NewChan[E any](s *Sim, name string, capacity int) *Chan[E] {
	c := &Chan[E]{s: s, cap: capacity}
	c.obj = s.newObject("chan", name, func() string {
		text := "empty"
		if len(c.buf) > 0 {
			values := make([]E, len(c.buf))
			for i, m := range c.buf {
				values[i] = m.value
			}
			text = fmt.Sprint(values)
		}
		if len(c.sendq) > 0 {
			text += fmt.Sprintf(", %d waiting to send", len(c.sendq))
		}
		if len(c.recvq) > 0 {
			text += fmt.Sprintf(", %d waiting to receive", len(c.recvq))
		}
		if c.closed {
			text += ", closed"
		}
		return text
	})
	return c
}

// others lists the other channels that goroutines blocked on this one are also
// waiting for. Completing such a select takes it out of those queues too, so an
// operation here can affect them.
func (c *Chan[E]) others() (a []access) {
	for _, q := range [][]*waiter[E]{c.sendq, c.recvq} {
		for _, w := range q {
			for _, arm := range w.wait.cases {
				if arm.obj != c.obj {
					a = append(a, access{arm.obj.id, exclusive})
				}
			}
		}
	}
	return a
}

func (c *Chan[E]) Send(v E) { choose([]Case{c.OnSend(v, nil)}, false) }

// Recv returns the next value. ok is false if the channel is closed and empty.
func (c *Chan[E]) Recv() (v E, ok bool) {
	choose([]Case{c.OnRecv(func(x E, k bool) { v, ok = x, k })}, false)
	return v, ok
}

func (c *Chan[E]) Close() {
	if c == nil {
		panic("close of nil channel")
	}
	c.s.do(&op{
		access: []access{{c.obj.id, exclusive}}, extra: c.others, desc: "close " + c.obj.name,
		run: func(int) {
			c.s.notef("closes %s", c.obj.name)
			if c.closed {
				panic("close of closed channel")
			}
			c.closed = true
			c.closedAt = c.s.cur.sync.clone()
			for len(c.recvq) > 0 {
				w := c.recvq[0]
				w.wait.g.sync.join(c.closedAt)
				c.s.complete(w.wait, w.index)
			}
			for len(c.sendq) > 0 {
				w := c.sendq[0]
				w.wait.closedSend = true
				c.s.complete(w.wait, w.index)
			}
		},
	})
}

// Case is one arm of a select, made by OnSend or OnRecv.
type Case struct {
	s       *Sim
	obj     *object
	desc    string
	others  func() []access
	ready   func() bool
	fire    func()                       // complete now; only when ready
	enqueue func(wait *selection, i int) // or wait in line
	dequeue func()
	after   func()
}

// nilWaits holds the ids of goroutines that wait on nothing but nil channels. A
// nil channel does not know its Sim, so blockForever cannot stop the goroutine
// there. It makes the goroutine unwind instead, which recover cannot prevent,
// and stayBlocked stops it at the next place that does know.
var nilWaits struct {
	ids   sync.Map
	count atomic.Int32 // lets stayBlocked skip the slow part
}

func blockForever() {
	nilWaits.ids.Store(goroutineID(), nil)
	nilWaits.count.Add(1)
	runtime.Goexit()
}

// stayBlocked never returns if the calling goroutine waits on a nil channel.
func (s *Sim) stayBlocked() {
	if s.aborted || nilWaits.count.Load() == 0 {
		return
	}
	if _, waits := nilWaits.ids.LoadAndDelete(goroutineID()); waits {
		nilWaits.count.Add(-1)
		s.cur.state = waiting
		s.cur.waitFor = "use a nil channel"
		s.pause(s.cur)
	}
}

// goroutineID reads the id from the first line of a stack trace, "goroutine 7
// [running]:". Go has no other way to get it.
func goroutineID() string {
	buf := make([]byte, 40)
	return strings.Fields(string(buf[:runtime.Stack(buf, false)]))[1]
}

// Select waits until one case can proceed, performs it, runs its callback and
// returns its index. When several are ready, the search tries each of them. As in
// Go, a case on a nil channel is never ready.
func Select(cases ...Case) int { return choose(cases, false) }

// TrySelect is a select with a default: it returns -1 if no case is ready.
func TrySelect(cases ...Case) int { return choose(cases, true) }

// OnSend is a select case that sends v and then calls then, which may be nil.
func (c *Chan[E]) OnSend(v E, then func()) Case {
	if c == nil {
		return Case{}
	}
	w := &waiter[E]{value: v}
	return Case{
		s: c.s, obj: c.obj, desc: "send on " + c.obj.name, others: c.others,
		ready:   func() bool { return c.closed || len(c.recvq) > 0 || len(c.buf) < c.cap },
		fire:    func() { c.send(v) },
		enqueue: func(wait *selection, i int) { w.wait, w.index = wait, i; c.sendq = append(c.sendq, w) },
		dequeue: func() { c.sendq = without(c.sendq, w) },
		after: func() {
			if then != nil {
				then()
			}
		},
	}
}

// OnRecv is a select case that receives and passes the result to then, which may
// be nil.
func (c *Chan[E]) OnRecv(then func(v E, ok bool)) Case {
	if c == nil {
		return Case{}
	}
	w := &waiter[E]{}
	return Case{
		s: c.s, obj: c.obj, desc: "receive from " + c.obj.name, others: c.others,
		ready:   func() bool { return c.closed || len(c.sendq) > 0 || len(c.buf) > 0 },
		fire:    func() { w.value, w.ok = c.recv() },
		enqueue: func(wait *selection, i int) { w.wait, w.index = wait, i; c.recvq = append(c.recvq, w) },
		dequeue: func() { c.recvq = without(c.recvq, w) },
		after: func() {
			if then != nil {
				then(w.value, w.ok)
			}
		},
	}
}

func choose(all []Case, hasDefault bool) int {
	var cases []Case // those on real channels
	var index []int  // and their place in all
	for i, c := range all {
		if c.s != nil {
			cases, index = append(cases, c), append(index, i)
		}
	}
	if len(cases) == 0 {
		if hasDefault {
			return -1
		}
		blockForever()
	}
	s := cases[0].s
	readyCases := func() (r []int) {
		for i, c := range cases {
			if c.ready() {
				r = append(r, i)
			}
		}
		return r
	}
	o := &op{desc: cases[0].desc}
	for i, c := range cases {
		o.access = append(o.access, access{c.obj.id, exclusive})
		if i > 0 {
			o.desc += " or " + c.desc
		}
	}
	if len(cases) > 1 {
		o.alts = func() int { return max(1, len(readyCases())) }
	}
	o.extra = func() (a []access) {
		for _, c := range cases {
			a = append(a, c.others()...)
		}
		return a
	}
	fired := -1
	var wait *selection
	o.run = func(alt int) {
		if r := readyCases(); len(r) > 0 {
			fired = r[alt]
			cases[fired].fire()
			return
		}
		if hasDefault {
			s.notef("finds nothing ready to %s", o.desc)
			return
		}
		s.notef("waits to %s", o.desc)
		wait = &selection{g: s.cur, cases: cases}
		for i, c := range cases {
			c.enqueue(wait, i)
		}
	}
	s.do(o)
	if wait != nil {
		wait.g.state = waiting
		wait.g.waitFor = o.desc
		s.pause(wait.g)
		if wait.closedSend {
			panic("send on closed channel")
		}
		fired = wait.fired
	}
	if fired < 0 {
		return -1
	}
	cases[fired].after()
	return index[fired]
}

// complete finishes another goroutine's blocked operation through case i. It
// takes that goroutine out of every queue it was in.
func (s *Sim) complete(wait *selection, i int) {
	wait.fired = i
	for _, c := range wait.cases {
		c.dequeue()
	}
	s.woken = append(s.woken, wait.g)
}

// send performs a send that can finish now.
func (c *Chan[E]) send(v E) {
	me := c.s.cur
	c.s.notef("sends %v on %s", v, c.obj.name)
	if c.closed {
		panic("send on closed channel")
	}
	m := message[E]{v, me.sync.clone()}
	if len(c.recvq) > 0 {
		w := c.recvq[0]
		c.s.notef("sends %v on %s to %s", v, c.obj.name, w.wait.g.name)
		c.received = append(c.received, w.wait.g.sync.clone())
		w.value, w.ok = v, true
		w.wait.g.sync.join(m.sent)
		c.s.complete(w.wait, w.index)
	} else {
		c.buf = append(c.buf, m)
	}
	c.countSend(me)
}

// countSend orders a completed send after the receive that made room for it.
func (c *Chan[E]) countSend(g *goroutine) {
	if n := c.sent - c.cap; n >= 0 {
		g.sync.join(c.received[n])
	}
	c.sent++
}

// recv performs a receive that can finish now.
func (c *Chan[E]) recv() (v E, ok bool) {
	me := c.s.cur
	if len(c.buf) == 0 && len(c.sendq) == 0 {
		c.s.notef("finds %s closed", c.obj.name)
		me.sync.join(c.closedAt)
		return v, false
	}
	c.received = append(c.received, me.sync.clone())
	// Pass a waiting sender's value through the buffer, even one of capacity
	// zero, so that values always leave in the order they were sent.
	from := ""
	if len(c.sendq) > 0 {
		w := c.sendq[0]
		c.buf = append(c.buf, message[E]{w.value, w.wait.g.sync.clone()})
		if c.cap == 0 {
			from = " sent by " + w.wait.g.name
		}
		c.countSend(w.wait.g)
		c.s.complete(w.wait, w.index)
	}
	m := c.buf[0]
	c.buf = append([]message[E](nil), c.buf[1:]...)
	me.sync.join(m.sent)
	c.s.notef("receives %v from %s%s", m.value, c.obj.name, from)
	return m.value, true
}

func without[E any](q []*waiter[E], w *waiter[E]) []*waiter[E] {
	for i := range q {
		if q[i] == w {
			return append(append([]*waiter[E](nil), q[:i]...), q[i+1:]...)
		}
	}
	return q
}
