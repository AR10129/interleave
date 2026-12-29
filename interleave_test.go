package interleave_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	il "github.com/AR10129/interleave"
)

func TestDetection(t *testing.T) {
	const none = il.FailureKind("")
	for _, c := range []struct {
		name string
		want il.FailureKind
		prog func(*il.Sim)
	}{
		{"unprotected writes race", il.DataRace, func(s *il.Sim) {
			x := il.NewVar(s, "x", 0)
			s.Go("a", func() { x.Store(1) })
			x.Store(2)
		}},
		{"a read lock released by the wrong goroutine", il.Misuse, func(s *il.Sim) {
			mu := il.NewRWMutex(s, "mu")
			s.Go("a", func() { mu.RLock() })
			mu.RUnlock()
		}},
		{"a read lock handed to another goroutine", none, func(s *il.Sim) {
			mu := il.NewRWMutex(s, "mu")
			mu.RLock()
			s.Go("a", mu.RUnlock)
			mu.Lock()
		}},
		{"recovering does not hide a negative wait group", il.Panic, func(s *il.Sim) {
			wg := il.NewWaitGroup(s, "wg")
			wg.Add(1)
			s.Go("a", wg.Done)
			s.Go("b", func() { defer func() { recover() }(); wg.Done() })
		}},
		{"a worker that recovers in a loop", il.Stuck, func(s *il.Sim) {
			jobs := il.NewChan[int](s, "jobs", 0)
			s.Go("worker", func() {
				for {
					func() { defer func() { recover() }(); jobs.Recv() }()
				}
			})
			jobs.Send(1)
		}},
		{"a nil channel switches a case off", none, func(s *il.Sim) {
			a, b := il.NewChan[int](s, "a", 1), il.NewChan[int](s, "b", 1)
			a.Send(1)
			b.Send(2)
			for range 2 {
				if il.Select(a.OnRecv(nil), b.OnRecv(nil)) == 0 {
					a = nil
				} else {
					b = nil
				}
			}
			s.Assert(a == nil && b == nil, "a case on a nil channel was chosen")
			s.Assert(il.TrySelect(a.OnRecv(nil), b.OnSend(1, nil)) == -1, "a nil channel was ready")
		}},
		{"waiting on a nil channel", il.Stuck, func(s *il.Sim) {
			var c *il.Chan[int]
			s.Go("a", func() { c.Recv() })
		}},
		{"main waiting on a nil channel", il.Deadlock, func(s *il.Sim) {
			var c *il.Chan[int]
			c.Send(1)
		}},
		{"recovering does not end a wait on a nil channel", il.Stuck, func(s *il.Sim) {
			var c *il.Chan[int]
			s.Go("a", func() { defer func() { recover() }(); c.Recv() })
		}},
		{"a worker that recovers in a loop on a nil channel", il.Stuck, func(s *il.Sim) {
			var c *il.Chan[int]
			s.Go("a", func() {
				for {
					func() { defer func() { recover() }(); c.Recv() }()
				}
			})
		}},
		{"a blocked goroutine does not run its deferred calls", il.Deadlock, func(s *il.Sim) {
			var c *il.Chan[int]
			wg := il.NewWaitGroup(s, "wg")
			wg.Add(1)
			s.Go("a", func() { defer wg.Done(); c.Recv() })
			wg.Wait()
		}},
		{"closing a nil channel", il.Panic, func(s *il.Sim) {
			var c *il.Chan[int]
			c.Close()
		}},
		{"reads alone do not race", none, func(s *il.Sim) {
			x := il.NewVar(s, "x", 0)
			s.Go("a", func() { x.Load() })
			x.Load()
		}},
		{"a write before go does not race", none, func(s *il.Sim) {
			x := il.NewVar(s, "x", 0)
			x.Store(1)
			s.Go("a", func() { x.Store(2) })
		}},
		{"goroutine exit orders nothing", il.DataRace, func(s *il.Sim) {
			x, at := il.NewVar(s, "x", 0), il.NewAtomic(s, "at", 0)
			s.Go("a", func() { at.Add(1); x.Store(1) })
			if at.Load() == 1 {
				x.Load()
			}
		}},
		{"a mutex orders", none, func(s *il.Sim) {
			x, mu := il.NewVar(s, "x", 0), il.NewMutex(s, "mu")
			inc := func() { mu.Lock(); defer mu.Unlock(); x.Store(x.Load() + 1) }
			s.Go("a", inc)
			inc()
		}},
		{"a read lock does not order writes", il.DataRace, func(s *il.Sim) {
			x, mu := il.NewVar(s, "x", 0), il.NewRWMutex(s, "mu")
			inc := func() { mu.RLock(); x.Store(1); mu.RUnlock() }
			s.Go("a", inc)
			inc()
		}},
		{"an atomic flag publishes", none, func(s *il.Sim) {
			x, flag := il.NewVar(s, "x", 0), il.NewAtomic(s, "flag", 0)
			s.Go("a", func() { x.Store(1); flag.Store(1) })
			if flag.Load() == 1 {
				s.Assert(x.Load() == 1, "flag seen before value")
			}
		}},
		{"a send orders before its receive", none, func(s *il.Sim) {
			x, c := il.NewVar(s, "x", 0), il.NewChan[int](s, "c", 1)
			s.Go("a", func() { x.Store(1); c.Send(0) })
			c.Recv()
			x.Load()
		}},
		{"an unbuffered receive orders before its send completes", none, func(s *il.Sim) {
			x, c := il.NewVar(s, "x", 0), il.NewChan[int](s, "c", 0)
			s.Go("a", func() { x.Store(1); c.Recv() })
			c.Send(0)
			x.Load()
		}},
		{"a buffered receive does not", il.DataRace, func(s *il.Sim) {
			x, c := il.NewVar(s, "x", 0), il.NewChan[int](s, "c", 1)
			s.Go("a", func() { x.Store(1); c.Recv() })
			c.Send(0)
			x.Load()
		}},
		{"a buffered channel works as a lock", none, func(s *il.Sim) {
			x, c := il.NewVar(s, "x", 0), il.NewChan[int](s, "c", 1)
			inc := func() { c.Send(0); x.Store(x.Load() + 1); c.Recv() }
			s.Go("a", inc)
			s.Go("b", inc)
			inc()
		}},
		{"close orders before the receive that sees it", none, func(s *il.Sim) {
			x, c := il.NewVar(s, "x", 0), il.NewChan[int](s, "c", 0)
			s.Go("a", func() { x.Store(1); c.Close() })
			c.Recv()
			x.Load()
		}},
		{"done orders before wait", none, func(s *il.Sim) {
			x, wg := il.NewVar(s, "x", 0), il.NewWaitGroup(s, "wg")
			wg.Add(1)
			s.Go("a", func() { x.Store(1); wg.Done() })
			wg.Wait()
			x.Load()
		}},
		{"opposite lock order deadlocks", il.Deadlock, func(s *il.Sim) {
			a, b, wg := il.NewMutex(s, "a"), il.NewMutex(s, "b"), il.NewWaitGroup(s, "wg")
			wg.Add(1)
			s.Go("g", func() { b.Lock(); a.Lock(); a.Unlock(); b.Unlock(); wg.Done() })
			a.Lock()
			b.Lock()
			b.Unlock()
			a.Unlock()
			wg.Wait()
		}},
		{"nobody receives", il.Stuck, func(s *il.Sim) {
			c := il.NewChan[int](s, "c", 0)
			s.Go("a", func() { c.Send(1) })
		}},
		{"nested read lock", il.Deadlock, func(s *il.Sim) {
			mu := il.NewRWMutex(s, "mu")
			s.Go("w", func() { mu.Lock(); mu.Unlock() })
			mu.RLock()
			mu.RLock()
			mu.RUnlock()
			mu.RUnlock()
		}},
		{"send on closed channel", il.Panic, func(s *il.Sim) {
			c := il.NewChan[int](s, "c", 1)
			s.Go("a", func() { c.Send(1) })
			c.Close()
		}},
		{"close wakes a blocked sender with a panic", il.Panic, func(s *il.Sim) {
			c := il.NewChan[int](s, "c", 0)
			s.Go("a", func() { c.Send(1) })
			c.Close()
		}},
		{"a recovered panic is not a failure", none, func(s *il.Sim) {
			c := il.NewChan[int](s, "c", 1)
			c.Close()
			defer func() { recover() }()
			c.Send(1)
		}},
		{"panic in the program itself", il.Panic, func(s *il.Sim) { panic("boom") }},
		{"negative wait group", il.Panic, func(s *il.Sim) { il.NewWaitGroup(s, "wg").Done() }},
		{"unlocking a free mutex", il.Misuse, func(s *il.Sim) { il.NewMutex(s, "mu").Unlock() }},
		{"select tries every ready case", il.BrokenRule, func(s *il.Sim) {
			a, b := il.NewChan[int](s, "a", 1), il.NewChan[int](s, "b", 1)
			a.Send(1)
			b.Send(1)
			s.Assert(il.Select(a.OnRecv(nil), b.OnRecv(nil)) == 0, "second case taken")
		}},
		{"a lost update needs one exact order", il.BrokenRule, func(s *il.Sim) {
			at, wg := il.NewAtomic(s, "at", 0), il.NewWaitGroup(s, "wg")
			wg.Add(2)
			for _, name := range []string{"a", "b"} {
				s.Go(name, func() { at.Store(at.Load() + 1); wg.Done() })
			}
			wg.Wait()
			s.Assert(at.Load() == 2, "lost an update")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, strategy := range []il.Strategy{il.Smart, il.Exhaustive} {
				r := il.Explore(c.prog, il.Options{Strategy: strategy})
				if r.Failure == nil {
					if c.want != none || !r.Complete {
						t.Errorf("%s: want %q, got %s", strategy, c.want, r)
					}
					continue
				}
				if r.Failure.Kind != c.want {
					t.Errorf("%s: want %q, got %s", strategy, c.want, r)
				}
				// The schedule has to survive being printed and read back.
				order, err := il.ParseSchedule(r.Failure.Schedule.String())
				if err != nil {
					t.Fatal(err)
				}
				for range 3 {
					again := il.Replay(c.prog, order, il.Options{}).Failure
					if again == nil || again.Message != r.Failure.Message || again.Kind != r.Failure.Kind {
						t.Fatalf("%s: replay gave %v, want %v", strategy, again, r.Failure)
					}
				}
			}
		})
	}
}

func TestFailureMessages(t *testing.T) {
	for want, prog := range map[string]func(*il.Sim){
		"main panicked: close of closed channel": func(s *il.Sim) {
			c := il.NewChan[int](s, "c", 0)
			c.Close()
			c.Close()
		},
		"main panicked: out of paper":                           func(*il.Sim) { panic("out of paper") },
		"main panicked: sync: negative WaitGroup counter":       func(s *il.Sim) { il.NewWaitGroup(s, "wg").Done() },
		"unlock of unlocked mutex mu":                           func(s *il.Sim) { il.NewMutex(s, "mu").Unlock() },
		"the answer is 41":                                      func(s *il.Sim) { s.Assert(false, "the answer is %d", 41) },
		"nobody can move: main is waiting to use a nil channel": func(*il.Sim) { var c *il.Chan[int]; c.Recv() },
	} {
		if r := il.Explore(prog, il.Options{}); r.Failure == nil || r.Failure.Message != want {
			t.Errorf("want %q, got %s", want, r)
		}
	}
}

func TestIgnoreRaces(t *testing.T) {
	prog := func(s *il.Sim) {
		x := il.NewVar(s, "x", 0)
		s.Go("a", func() { x.Store(1) })
		s.Assert(x.Load() == 0, "saw the write")
	}
	if r := il.Explore(prog, il.Options{IgnoreRaces: true}); r.Failure == nil || r.Failure.Kind != il.BrokenRule {
		t.Errorf("want the broken rule, got %s", r)
	}
}

func TestLimitsAreNotSuccess(t *testing.T) {
	forever := func(s *il.Sim) {
		at := il.NewAtomic(s, "at", 0)
		for at.Load() == 0 {
		}
	}
	r := il.Explore(forever, il.Options{MaxSteps: 50, MaxExecutions: 20})
	if r.Complete || r.Truncated == 0 {
		t.Errorf("an endless program was reported as covered: %+v", r)
	}
	f := &recorder{}
	il.Check(f, forever, il.Options{MaxSteps: 50, MaxExecutions: 20})
	if !strings.Contains(f.fatal, "not every order was tried") {
		t.Errorf("Check said %q", f.fatal)
	}
}

func TestUnrepeatableProgramIsReported(t *testing.T) {
	runs := 0
	r := il.Explore(func(s *il.Sim) {
		runs++
		at := il.NewAtomic(s, "at", 0)
		s.Go("a", func() { at.Add(1) })
		if runs == 1 {
			at.Add(1)
		}
		at.Add(1)
		if runs == 1 {
			at.Add(1)
		}
	}, il.Options{Strategy: il.Exhaustive})
	if r.Failure == nil || r.Failure.Kind != il.NotRepeatable {
		t.Errorf("want a report that the program is not repeatable, got %s", r)
	}
}

func TestScheduleText(t *testing.T) {
	o := il.Schedule{{0, 0}, {2, 1}, {10, 0}}
	if got := o.String(); got != "0,2:1,10" {
		t.Errorf("got %q", got)
	}
	for _, bad := range []string{"x", "1,,2", "-1", "1:x", "1:-2"} {
		if _, err := il.ParseSchedule(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	r := il.Replay(func(s *il.Sim) {}, il.Schedule{{5, 0}}, il.Options{})
	if r.Failure == nil || r.Failure.Kind != il.NotRepeatable {
		t.Errorf("a schedule for another program was accepted: %s", r)
	}
}

func TestExecutionsLeaveNothingBehind(t *testing.T) {
	before := runtime.NumGoroutine()
	il.Explore(func(s *il.Sim) {
		c := il.NewChan[int](s, "c", 0)
		for i := range 3 {
			s.Go(fmt.Sprint("g", i), func() { c.Send(i) })
		}
		c.Recv()
	}, il.Options{Strategy: il.Exhaustive, CountFailures: true, MaxExecutions: 500})
	after := runtime.NumGoroutine()
	for i := 0; i < 100 && after > before; i++ {
		time.Sleep(10 * time.Millisecond) // the last one may still be exiting
		after = runtime.NumGoroutine()
	}
	if after > before {
		t.Errorf("%d goroutines before, %d after", before, after)
	}
}

func TestCallerMayBeLockedToItsThread(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	r := il.Explore(func(s *il.Sim) { il.NewChan[int](s, "c", 0).Recv() }, il.Options{})
	if r.Failure == nil || r.Failure.Kind != il.Deadlock {
		t.Errorf("want a deadlock, got %s", r)
	}
}

func TestFailNowEndsTheTest(t *testing.T) {
	ended := make(chan bool)
	go func() {
		returned := false
		defer func() { ended <- !returned }()
		il.Explore(func(*il.Sim) { runtime.Goexit() }, il.Options{}) // as FailNow does
		returned = true
	}()
	if !<-ended {
		t.Error("Explore carried on")
	}
}

type recorder struct{ fatal string }

func (r *recorder) Helper()                        {}
func (r *recorder) Logf(string, ...any)            {}
func (r *recorder) Fatalf(format string, a ...any) { r.fatal = fmt.Sprintf(format, a...) }

func BenchmarkExecution(b *testing.B) {
	steps := 0
	for b.Loop() {
		r := il.Explore(func(s *il.Sim) {
			mu, x, wg := il.NewMutex(s, "mu"), il.NewVar(s, "x", 0), il.NewWaitGroup(s, "wg")
			wg.Add(3)
			for range 3 {
				s.Go("g", func() { mu.Lock(); x.Store(x.Load() + 1); mu.Unlock(); wg.Done() })
			}
			wg.Wait()
		}, il.Options{})
		steps += r.Steps
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(steps), "ns/step")
}
