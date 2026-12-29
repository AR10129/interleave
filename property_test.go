package interleave

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// These tests compare the smart search with brute force on small random
// programs. Two executions are equivalent when they have the same partial order
// of dependent steps. Skipping work is only right if the smart search still sees
// every class of equivalent executions, and only worth it if it sees each once.

type action struct{ kind, a, b int }

const numActions = 19

// randomProgram makes up to three goroutines with a few random operations over
// a small set of shared objects. Many such programs deadlock or panic.
func randomProgram(r *rand.Rand, first, count int) (func(*Sim), string) {
	scripts := make([][]action, 2+r.IntN(2))
	for i := range scripts {
		for range 1 + r.IntN(7-2*len(scripts)+2) {
			scripts[i] = append(scripts[i], action{first + r.IntN(count), r.IntN(2), r.IntN(2)})
		}
	}
	capacity := r.IntN(3)
	return func(s *Sim) {
		vars := []*Var[int]{NewVar(s, "x", 0), NewVar(s, "y", 0)}
		mus := []*Mutex{NewMutex(s, "m"), NewMutex(s, "n")}
		chans := []*Chan[int]{NewChan[int](s, "c", capacity), NewChan[int](s, "d", 0)}
		rw := NewRWMutex(s, "rw")
		wg := NewWaitGroup(s, "wg")
		at := NewAtomic(s, "at", 0)
		for i, script := range scripts {
			s.Go(fmt.Sprint("g", i), func() {
				for n, x := range script {
					switch x.kind {
					case 0:
						vars[x.a].Load()
					case 1:
						vars[x.a].Store(10*i + n)
					case 2:
						vars[x.a].Store(vars[x.b].Load() + 1)
					case 3:
						mus[x.a].Lock()
						vars[x.b].Store(i)
						mus[x.a].Unlock()
					case 4:
						mus[x.a].Lock()
					case 5:
						if mus[x.a].TryLock() {
							mus[x.a].Unlock()
						}
					case 6:
						rw.RLock()
						vars[x.a].Load()
						rw.RUnlock()
					case 7:
						rw.Lock()
						rw.Unlock()
					case 8:
						if x.b == 0 {
							rw.RLock()
						} else {
							rw.RUnlock() // often another goroutine's lock, or nobody's
						}
					case 9:
						wg.Add(1)
					case 10:
						if x.b == 0 {
							wg.Add(1)
							wg.Done()
						} else {
							func() {
								defer func() { recover() }()
								wg.Done()
							}()
						}
					case 11:
						wg.Wait()
					case 12:
						at.Add(1)
					case 13:
						at.CompareAndSwap(at.Load(), 7)
					case 14:
						chans[x.a].Send(10*i + n)
					case 15:
						chans[x.a].Recv()
					case 16:
						Select(chans[0].OnRecv(nil), chans[1].OnRecv(nil))
					case 17:
						if x.b == 0 {
							Select(chans[0].OnSend(n, nil), chans[1].OnRecv(nil))
						} else {
							TrySelect(chans[x.a].OnRecv(nil), chans[1-x.a].OnSend(n, nil))
						}
					case 18:
						if x.b == 0 {
							chans[x.a].Close()
						} else {
							at.Load()
						}
					}
				}
			})
		}
	}, fmt.Sprint(scripts, " capacity ", capacity)
}

// class identifies an execution up to reordering of independent steps: every
// goroutine's steps, each with everything that had to happen before it.
func traceClass(s *Sim) string {
	per := make([]strings.Builder, len(s.gs))
	for _, st := range s.steps {
		fmt.Fprint(&per[st.g], st.alt, st.order, ";")
	}
	var b strings.Builder
	for i := range per {
		b.WriteString(per[i].String() + "|")
	}
	return b.String()
}

func classes(prog func(*Sim), strategy Strategy, limit int) (seen map[string]int, crashed bool, r Report) {
	seen = map[string]int{}
	r = Explore(prog, Options{
		Strategy: strategy, MaxExecutions: limit, IgnoreRaces: true, CountFailures: true, keepGoing: true,
		observe: func(s *Sim) {
			// After a panic the other goroutines are cut short, which has no
			// counterpart in another order. Deadlocks are ordinary endings.
			if s.failure == nil || s.failure.Kind == Deadlock || s.failure.Kind == Stuck {
				seen[traceClass(s)]++
			} else {
				crashed = true
			}
		},
	})
	return seen, crashed, r
}

func testAgainstBruteForce(t *testing.T, first, count, programs int) {
	const limit = 3_000 // a program that needs more is skipped
	compared, total, smartTotal := 0, 0, 0
	for seed := range uint64(programs) {
		prog, text := randomProgram(rand.New(rand.NewPCG(seed, uint64(first))), first, count)
		all, crashed, slow := classes(prog, Exhaustive, limit)
		if !slow.Complete {
			continue
		}
		some, _, quick := classes(prog, Smart, limit)
		if !quick.Complete {
			t.Fatalf("seed %d: smart search did not finish but exhaustive did\n%s", seed, text)
		}
		stopped := Explore(prog, Options{IgnoreRaces: true})
		if (stopped.Failure != nil) != (slow.Failure != nil) {
			t.Fatalf("seed %d: exhaustive failure %v, smart failure %v\n%s", seed, slow.Failure, stopped.Failure, text)
		}
		racySlow := Explore(prog, Options{Strategy: Exhaustive, MaxExecutions: limit})
		racyQuick := Explore(prog, Options{})
		if (racySlow.Failure != nil) != (racyQuick.Failure != nil) {
			t.Fatalf("seed %d, with races: exhaustive %v, smart %v\n%s", seed, racySlow.Failure, racyQuick.Failure, text)
		}
		// Once a panic cuts executions short the classes cannot be compared.
		if crashed {
			continue
		}
		compared++
		total += slow.Executions
		smartTotal += quick.Executions
		for c := range all {
			if some[c] == 0 {
				t.Fatalf("seed %d: smart search missed a class (%d of %d seen)\n%s", seed, len(some), len(all), text)
			}
		}
		for _, n := range some {
			if n != 1 {
				t.Fatalf("seed %d: smart search ran equivalent executions %d times\n%s", seed, n, text)
			}
		}
	}
	t.Logf("%d of %d programs compared: %d executions exhaustively, %d smart", compared, programs, total, smartTotal)
	if compared < programs/5 {
		t.Errorf("only %d of %d programs were comparable", compared, programs)
	}
}

func TestSmartMatchesBruteForce(t *testing.T) {
	programs := 400
	if raceBuild {
		programs = 20 // every execution is many times slower
	}
	for _, group := range []struct {
		name         string
		first, count int
	}{
		{"variables and locks", 0, 6},
		{"read-write locks", 6, 3},
		{"wait groups and atomics", 9, 5},
		{"channels", 14, 2},
		{"channels and select", 14, 5},
		{"everything", 0, numActions},
	} {
		t.Run(group.name, func(t *testing.T) {
			t.Parallel()
			testAgainstBruteForce(t, group.first, group.count, programs)
		})
	}
}
