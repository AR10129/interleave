package interleave

import "fmt"

// Mutex behaves like sync.Mutex: when several goroutines wait, any of them may
// get it next.
type Mutex struct {
	s      *Sim
	obj    *object
	holder *goroutine
	freed  clock
}

func NewMutex(s *Sim, name string) *Mutex {
	m := &Mutex{s: s}
	m.obj = s.newObject("mutex", name, func() string {
		if m.holder == nil {
			return "free"
		}
		return "held by " + m.holder.name
	})
	return m
}

func (m *Mutex) take() {
	m.holder = m.s.cur
	m.holder.sync.join(m.freed)
}

func (m *Mutex) Lock() {
	m.s.do(&op{
		kind: opLock, access: []access{{m.obj.id, exclusive}}, desc: "lock " + m.obj.name,
		enabled: func() bool { return m.holder == nil },
		run:     func(int) { m.take(); m.s.notef("locks %s", m.obj.name) },
	})
}

// TryLock takes the mutex if it is free, and reports whether it did.
func (m *Mutex) TryLock() (ok bool) {
	m.s.do(&op{
		access: []access{{m.obj.id, exclusive}}, desc: "try to lock " + m.obj.name,
		run: func(int) {
			if ok = m.holder == nil; ok {
				m.take()
				m.s.notef("locks %s", m.obj.name)
			} else {
				m.s.notef("fails to lock %s", m.obj.name)
			}
		},
	})
	return ok
}

func (m *Mutex) Unlock() {
	m.s.do(&op{
		kind: opUnlock, access: []access{{m.obj.id, exclusive}}, desc: "unlock " + m.obj.name,
		run: func(int) {
			m.s.notef("unlocks %s", m.obj.name)
			if m.holder == nil {
				m.s.fail(Misuse, "unlock of unlocked mutex %s", m.obj.name)
			}
			m.holder = nil
			m.freed = m.s.cur.sync.clone()
		},
	})
}

// RWMutex behaves like sync.RWMutex, including its best-known trap: once a
// writer is waiting, new readers have to wait behind it.
type RWMutex struct {
	s         *Sim
	obj       *object
	writer    *goroutine // the writer that holds the lock or is next in line
	held      bool
	readers   int
	lent      map[*goroutine]int // read locks each goroutine took and still holds
	unpaired  bool               // some RUnlock was not for its own goroutine's RLock
	freed     clock              // released by writers
	readFreed clock              // released by readers
}

func NewRWMutex(s *Sim, name string) *RWMutex {
	m := &RWMutex{s: s, lent: map[*goroutine]int{}}
	m.obj = s.newObject("rwmutex", name, func() string {
		switch {
		case m.held:
			return "held by " + m.writer.name
		case m.writer != nil:
			return fmt.Sprintf("%d reading, %s next", m.readers, m.writer.name)
		case m.readers > 0:
			return fmt.Sprintf("%d reading", m.readers)
		}
		return "free"
	})
	return m
}

// Lock takes two steps, as in the standard library: get in line, which stops new
// readers, then wait for the current readers to leave.
func (m *RWMutex) Lock() {
	x := []access{{m.obj.id, exclusive}}
	m.s.do(&op{
		kind: opRWAnnounce, access: x, desc: "queue for writing on " + m.obj.name,
		enabled: func() bool { return m.writer == nil },
		run:     func(int) { m.writer = m.s.cur; m.s.notef("queues to write-lock %s", m.obj.name) },
	})
	m.s.do(&op{
		kind: opRWLock, access: x, desc: "write-lock " + m.obj.name,
		enabled: func() bool { return m.readers == 0 },
		run: func(int) {
			m.held = true
			m.s.cur.sync.join(m.freed)
			m.s.cur.sync.join(m.readFreed)
			m.s.notef("write-locks %s", m.obj.name)
		},
	})
}

func (m *RWMutex) Unlock() {
	m.s.do(&op{
		kind: opRWUnlock, access: []access{{m.obj.id, exclusive}}, desc: "write-unlock " + m.obj.name,
		run: func(int) {
			m.s.notef("write-unlocks %s", m.obj.name)
			if !m.held {
				m.s.fail(Misuse, "write-unlock of %s, which is not write-locked", m.obj.name)
			}
			m.held, m.writer = false, nil
			m.freed = m.s.cur.sync.clone()
		},
	})
}

func (m *RWMutex) RLock() {
	m.s.do(&op{
		kind: opRLock, access: []access{{m.obj.id, sharing}}, desc: "read-lock " + m.obj.name,
		enabled: func() bool { return m.writer == nil },
		run: func(int) {
			m.readers++
			m.lent[m.s.cur]++
			m.s.cur.sync.join(m.freed)
			m.s.notef("read-locks %s", m.obj.name)
		},
	})
}

// RUnlock may release a read lock that another goroutine took. Then it matters
// whether it runs before or after that RLock. Releasing one's own lock commutes
// with other readers, as long as nobody has released it already.
func (m *RWMutex) RUnlock() {
	g := m.s.cur
	own := func() bool { return m.lent[g] > 0 && !m.unpaired }
	m.s.do(&op{
		extra: func() []access {
			if own() {
				return nil
			}
			return []access{{m.obj.id, exclusive}}
		},
		kind: opRUnlock, access: []access{{m.obj.id, sharing}}, desc: "read-unlock " + m.obj.name,
		run: func(int) {
			m.s.notef("read-unlocks %s", m.obj.name)
			if m.readers == 0 {
				m.s.fail(Misuse, "read-unlock of %s, which is not read-locked", m.obj.name)
			}
			m.unpaired = !own()
			m.lent[g]--
			m.readers--
			m.readFreed.join(m.s.cur.sync)
		},
	})
}

// WaitGroup behaves like sync.WaitGroup.
type WaitGroup struct {
	s     *Sim
	obj   *object
	count int
	freed clock
}

func NewWaitGroup(s *Sim, name string) *WaitGroup {
	w := &WaitGroup{s: s}
	w.obj = s.newObject("waitgroup", name, func() string { return fmt.Sprint(w.count) })
	return w
}

func (w *WaitGroup) Add(n int) {
	w.add(n, opOther, exclusive, fmt.Sprintf("add %d to %s", n, w.obj.name))
}

// Done calls commute with each other: whichever comes first, the counter ends
// up the same and only the last one can release Wait.
func (w *WaitGroup) Done() { w.add(-1, opDone, finishing, "mark "+w.obj.name+" done") }

func (w *WaitGroup) add(n int, k kind, c class, desc string) {
	w.s.do(&op{
		kind: k, access: []access{{w.obj.id, c}}, desc: desc,
		run: func(int) {
			w.count += n
			w.freed.join(w.s.cur.sync)
			if n == -1 {
				w.s.notef("calls %s.Done, %d left", w.obj.name, w.count)
			} else {
				w.s.notef("adds %d to %s, now %d", n, w.obj.name, w.count)
			}
			if w.count < 0 {
				// Which Done goes below zero depends on the order, so this must be
				// a failure even if one of them recovers from the panic.
				w.s.fail(Panic, "%s panicked: sync: negative WaitGroup counter", w.s.cur.name)
			}
		},
	})
}

func (w *WaitGroup) Wait() {
	w.s.do(&op{
		kind: opWait, access: []access{{w.obj.id, reading}}, desc: "get past " + w.obj.name + ".Wait",
		enabled: func() bool { return w.count == 0 },
		run: func(int) {
			w.s.cur.sync.join(w.freed)
			w.s.notef("finishes waiting for %s", w.obj.name)
		},
	})
}
