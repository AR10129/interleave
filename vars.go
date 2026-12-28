package interleave

import "fmt"

// Var is an ordinary shared variable. Like a real one it does not synchronise
// anything, so unprotected use from two goroutines is reported as a data race.
type Var[E any] struct {
	s     *Sim
	obj   *object
	value E
	write touchPoint
	reads []touchPoint // the latest read by each goroutine since the last write
}

// touchPoint remembers who accessed a variable and when.
type touchPoint struct {
	g     *goroutine
	epoch uint32
	step  int
}

func NewVar[E any](s *Sim, name string, initial E) *Var[E] {
	v := &Var[E]{s: s, value: initial}
	v.obj = s.newObject("var", name, func() string { return fmt.Sprint(v.value) })
	return v
}

func (v *Var[E]) Load() (out E) {
	v.s.do(&op{
		access: []access{{v.obj.id, reading}}, desc: "read " + v.obj.name,
		run: func(int) {
			out = v.value
			v.s.notef("reads %s = %v", v.obj.name, out)
			v.check(v.write, "read", "write")
			me := v.here()
			for i := range v.reads {
				if v.reads[i].g == me.g {
					v.reads[i] = me
					return
				}
			}
			v.reads = append(v.reads, me)
		},
	})
	return out
}

func (v *Var[E]) Store(x E) {
	v.s.do(&op{
		access: []access{{v.obj.id, exclusive}}, desc: "write " + v.obj.name,
		run: func(int) {
			v.value = x
			v.s.notef("writes %s = %v", v.obj.name, x)
			v.check(v.write, "write", "write")
			for _, r := range v.reads {
				v.check(r, "write", "read")
			}
			v.write, v.reads = v.here(), v.reads[:0]
		},
	})
}

func (v *Var[E]) here() touchPoint {
	g := v.s.cur
	return touchPoint{g, g.sync.at(g.id), len(v.s.steps) - 1}
}

// check reports a race if nothing orders the earlier access before this one.
func (v *Var[E]) check(earlier touchPoint, mine, theirs string) {
	me := v.s.cur
	if v.s.ignoreRaces || earlier.g == nil || earlier.g == me || me.sync.at(earlier.g.id) >= earlier.epoch {
		return
	}
	v.s.setFailure(DataRace, fmt.Sprintf("%s's %s of %s and %s's %s have nothing ordering them",
		earlier.g.name, theirs, v.obj.name, me.name, mine))
	v.s.failure.Steps = []int{earlier.step + 1, len(v.s.steps)}
	v.s.fail(DataRace, "")
}

// Atomic behaves like atomic.Int64.
type Atomic struct {
	s     *Sim
	obj   *object
	value int64
	freed clock
}

func NewAtomic(s *Sim, name string, initial int64) *Atomic {
	a := &Atomic{s: s, value: initial}
	a.obj = s.newObject("atomic", name, func() string { return fmt.Sprint(a.value) })
	return a
}

func (a *Atomic) do(c class, desc string, run func(g *goroutine)) {
	a.s.do(&op{
		access: []access{{a.obj.id, c}}, desc: desc + " " + a.obj.name,
		run: func(int) { run(a.s.cur) },
	})
}

func (a *Atomic) Load() (out int64) {
	a.do(reading, "atomically read", func(g *goroutine) {
		out = a.value
		g.sync.join(a.freed)
		a.s.notef("atomically reads %s = %d", a.obj.name, out)
	})
	return out
}

func (a *Atomic) Store(x int64) {
	a.do(exclusive, "atomically write", func(g *goroutine) {
		a.value = x
		a.freed = g.sync.clone()
		a.s.notef("atomically writes %s = %d", a.obj.name, x)
	})
}

func (a *Atomic) Add(n int64) (out int64) {
	a.do(exclusive, "atomically add to", func(g *goroutine) {
		a.value += n
		out = a.value
		g.sync.join(a.freed)
		a.freed = g.sync.clone()
		a.s.notef("atomically adds %d to %s, now %d", n, a.obj.name, out)
	})
	return out
}

func (a *Atomic) CompareAndSwap(old, new int64) (ok bool) {
	a.do(exclusive, "compare and swap", func(g *goroutine) {
		g.sync.join(a.freed)
		if ok = a.value == old; ok {
			a.value = new
			a.freed = g.sync.clone()
			a.s.notef("swaps %s from %d to %d", a.obj.name, old, new)
		} else {
			a.s.notef("fails to swap %s: it is %d, not %d", a.obj.name, a.value, old)
		}
	})
	return ok
}
