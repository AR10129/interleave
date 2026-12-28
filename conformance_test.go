package interleave

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

// These tests run the same random programs on Interleave and on real goroutines
// with the real sync package. Whatever real Go does must be among the results
// Interleave predicts.

type world struct {
	spawn          func(name string, fn func())
	wait           func()
	lock, unlock   func()
	rlock, runlock func()
	wlock, wunlock func()
	add            func(n int64) int64
	send           func(ch, v int)
	recv           func(ch int) int
	either         func() (ch, v int)
	try            func(ch int) int
	load           func() int
	store          func(int)
	jitter         func()
}

func simWorld(s *Sim, capacity int) world {
	wg := NewWaitGroup(s, "wg")
	mu, rw, at, x := NewMutex(s, "mu"), NewRWMutex(s, "rw"), NewAtomic(s, "at", 0), NewVar(s, "x", 0)
	ch := []*Chan[int]{NewChan[int](s, "a", capacity), NewChan[int](s, "b", 0)}
	return world{
		spawn: func(name string, fn func()) { wg.Add(1); s.Go(name, func() { fn(); wg.Done() }) },
		wait:  wg.Wait, lock: mu.Lock, unlock: mu.Unlock,
		rlock: rw.RLock, runlock: rw.RUnlock, wlock: rw.Lock, wunlock: rw.Unlock,
		add: at.Add, send: func(c, v int) { ch[c].Send(v) },
		recv: func(c int) int { v, _ := ch[c].Recv(); return v },
		either: func() (c, v int) {
			c = Select(ch[0].OnRecv(func(x int, _ bool) { v = x }), ch[1].OnRecv(func(x int, _ bool) { v = x }))
			return c, v
		},
		try: func(c int) int {
			v := -1
			TrySelect(ch[c].OnRecv(func(x int, _ bool) { v = x }))
			return v
		},
		load: x.Load, store: x.Store, jitter: func() {},
	}
}

func realWorld(capacity int) world {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var rw sync.RWMutex
	var at atomic.Int64
	x := 0
	ch := []chan int{make(chan int, capacity), make(chan int)}
	return world{
		spawn: func(_ string, fn func()) { wg.Add(1); go func() { defer wg.Done(); fn() }() },
		wait:  wg.Wait, lock: mu.Lock, unlock: mu.Unlock,
		rlock: rw.RLock, runlock: rw.RUnlock, wlock: rw.Lock, wunlock: rw.Unlock,
		add: at.Add, send: func(c, v int) { ch[c] <- v },
		recv: func(c int) int { return <-ch[c] },
		either: func() (int, int) {
			select {
			case v := <-ch[0]:
				return 0, v
			case v := <-ch[1]:
				return 1, v
			}
		},
		try: func(c int) int {
			select {
			case v := <-ch[c]:
				return v
			default:
				return -1
			}
		},
		load: func() int { return x }, store: func(v int) { x = v },
		jitter: func() {
			for range rand.IntN(3) {
				runtime.Gosched()
			}
		},
	}
}

// interpret runs scripts and returns everything each goroutine observed.
func interpret(w world, scripts [][]action) string {
	seen := make([]string, len(scripts))
	for i, script := range scripts {
		w.spawn(fmt.Sprint("g", i), func() {
			for n, a := range script {
				w.jitter()
				switch v := 10*(i+1) + n; a.kind {
				case 0:
					w.lock()
					old := w.load()
					w.store(old*3 + v)
					w.unlock()
					seen[i] += fmt.Sprint(old, " ")
				case 1:
					seen[i] += fmt.Sprint(w.add(int64(v)), " ")
				case 2:
					w.send(a.a, v)
				case 3:
					seen[i] += fmt.Sprint(w.recv(a.a), " ")
				case 4:
					c, got := w.either()
					seen[i] += fmt.Sprint(c, ":", got, " ")
				case 5:
					seen[i] += fmt.Sprint("try ", w.try(a.a), " ")
				case 6:
					w.rlock()
					seen[i] += fmt.Sprint(w.add(0), " ")
					w.runlock()
				case 7:
					w.wlock()
					w.add(100)
					w.wunlock()
				}
			}
		})
	}
	w.wait()
	return fmt.Sprintf("%q", seen)
}

func TestRealGoStaysWithinPredictions(t *testing.T) {
	programs, runs, distinct := 0, 0, 0
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 99))
		scripts := make([][]action, 2+r.IntN(2))
		for i := range scripts {
			for range 1 + r.IntN(3) {
				scripts[i] = append(scripts[i], action{r.IntN(8), r.IntN(2), 0})
			}
		}
		capacity := r.IntN(3)
		predicted := map[string]bool{}
		var last string
		rep := Explore(func(s *Sim) { last = interpret(simWorld(s, capacity), scripts) }, Options{
			MaxExecutions: 3000, observe: func(*Sim) { predicted[last] = true },
		})
		if !rep.Complete || rep.Failure != nil {
			continue // may block forever for real
		}
		programs++
		seen := map[string]bool{}
		for range 40 {
			got := interpret(realWorld(capacity), scripts)
			runs++
			seen[got] = true
			if !predicted[got] {
				t.Fatalf("seed %d: real Go produced %s, which was not predicted\nscripts %v capacity %d", seed, got, scripts, capacity)
			}
		}
		distinct += len(seen)
	}
	t.Logf("%d programs, %d real runs, %d distinct results, all predicted", programs, runs, distinct)
	if programs < 500 {
		t.Errorf("only %d programs were usable", programs)
	}
}
