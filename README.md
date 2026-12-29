# Interleave

Interleave finds the order of goroutines that breaks a concurrent Go program, then replays that order step by step.

Concurrency bugs are hard to catch because they depend on timing. A test can pass thousands of times and fail in production. Interleave takes control of the order goroutines run in and works through the possibilities. When an order fails, it prints the exact steps, and the same failure happens every time you replay them.

**[Try the demo in your browser](https://ar10129.github.io/interleave/) · [Watch the 42-second video](https://youtu.be/Skc-HrM9icQ)**

<a href="https://youtu.be/Skc-HrM9icQ"><img src=".github/demo-video.png" width="640" alt="Video: Interleave replays a real Kubernetes deadlock"></a>

## Example

Two people withdraw ₹100 from an account that holds ₹100. Each access is locked, so there is no data race and `go test -race` has nothing to report.

```go
func TestWithdraw(t *testing.T) {
	interleave.Check(t, func(s *interleave.Sim) {
		balance := interleave.NewVar(s, "balance", 100)
		mu := interleave.NewMutex(s, "mu")
		wg := interleave.NewWaitGroup(s, "wg")

		withdraw := func(amount int) {
			mu.Lock()
			enough := balance.Load() >= amount
			mu.Unlock()
			if enough {
				mu.Lock()
				balance.Store(balance.Load() - amount)
				mu.Unlock()
			}
			wg.Done()
		}

		wg.Add(2)
		s.Go("alice", func() { withdraw(100) })
		s.Go("bob", func() { withdraw(100) })
		wg.Wait()
		s.Assert(balance.Load() >= 0, "the balance is %d", balance.Load())
	}, interleave.Options{})
}
```

The second order it tries fails (some steps left out here):

```
broken rule: the balance is -100
found in execution 2
    2  alice  locks mu
    3  alice  reads balance = 100
    4  alice  unlocks mu
    5  bob    locks mu
    6  bob    reads balance = 100
   ...
   10  bob    writes balance = 0
   ...
   15  alice  writes balance = -100
schedule: 0,1,1,1,2,2,2,2,2,2,2,2,1,1,1,1,1,0,0,0
```

## Use it in your project

Go 1.25 or later is required. There are no other dependencies.

```
go get github.com/AR10129/interleave
```

1. Pick a small piece of concurrent code, and write it in a test with Interleave's types: `Mutex` for `sync.Mutex`, `Chan` for a channel, `Var` for a shared variable, `s.Go` for `go`.
2. State what must be true with `s.Assert`. Deadlocks, data races and panics are found without it.
3. Run `go test`. A failure prints the steps and a schedule.

To run a failing order again, for example while debugging, move the program into a function of its own and pass it the schedule:

```go
order, err := interleave.ParseSchedule("0,1,1,1,2,2,2,2,2,2,2,2,1,1,1,1,1,0,0,0")
if err != nil {
	t.Fatal(err)
}
t.Log(interleave.Replay(withdrawTwice, order, interleave.Options{}))
```

## Try the examples

From a copy of this repository:

```
go run ./cmd/demo                 # browser demo on http://localhost:8080
go run ./cmd/interleave           # list the example programs
go run ./cmd/interleave bank      # find a bug and print the steps
go run ./cmd/interleave -compare  # smart search against brute force
```

The demo runs the same engine, compiled to WebAssembly, in the browser. It needs no server.

## How it fits together

```mermaid
flowchart TD
  T[Go test] --> S
  C[Command line] --> S
  B[Browser demo] --> S
  S[Search<br>picks who<br>goes next] -->|order to run| D[Scheduler<br>one goroutine<br>at a time]
  D -->|steps taken| S
  D <-->|stops before every<br>shared operation| P[Your program<br>on Interleave<br>types]
  D --> F[Failure checks]
  F -->|failing order| R[Replay<br>step by step]
```

## What it finds

| Failure | Meaning |
| --- | --- |
| Deadlock | No goroutine can move, and the main one has not finished |
| Stuck goroutine | The main goroutine finished, but others are blocked for ever |
| Data race | Two accesses to a variable, at least one a write, with nothing ordering them |
| Broken rule | An `Assert` in the program is false |
| Panic | For example, a send on a closed channel or a negative wait group |
| Misuse | For example, unlocking a mutex that is not locked |

It provides `Go`, `Mutex`, `RWMutex`, `WaitGroup`, `Chan`, `Select`, `TrySelect`, `Var` and `Atomic`. They follow the rules of the standard library, including the less obvious ones, such as a waiting writer blocking new readers.

## A real bug: the Kubernetes kubelet

In 2015 a kubelet, the Kubernetes agent on each node, could freeze when a user deleted many pods at once ([kubernetes#10182](https://github.com/kubernetes/kubernetes/pull/10182)). `SetPodStatus` put updates on a channel while it held a lock. The one goroutine that emptied the channel needed the same lock whenever an update failed. Once the channel was full, each waited for the other.

The channel had room for 1,000 updates, so with fewer pods than that nothing goes wrong. The [version for Interleave](examples/kubelet_buggy.go) keeps the lock and the channel, but with room for one update and three pods. The API server is replaced by an update that always fails.

```
go run ./cmd/interleave kubelet         # deadlock, in the first order it tries
go run ./cmd/interleave -fixed kubelet  # the Kubernetes fix: no failure in any order
```

## How the search works

Each goroutine stops just before every operation on a shared object, and the search picks who goes next. Trying every order soon becomes impossible, but most orders cannot differ in their result. If two goroutines touch different objects, it does not matter who goes first.

The smart search uses this. It runs one order, looks for pairs of steps that could have happened the other way round with a different result, and goes back only to those. This is dynamic partial-order reduction [1]. Sleep sets [2] stop it from reaching the same result by a second route. If it reaches its limit first, it reports that the search is incomplete.

```mermaid
flowchart TD
  A[Run one order] --> B{Failed?}
  B -->|yes| C[Replay it,<br>print steps]
  B -->|no| D[Plan swaps<br>that could<br>change the<br>result]
  D --> F{Plans left?}
  F -->|yes| A
  F -->|no| G[Every result<br>covered]
```

The repaired example programs, and a group of workers that mostly use counters of their own and then share one lock:

| Program | Every order | Smart search |
| --- | ---: | ---: |
| Double withdrawal | 10 | 2 |
| Dining philosophers | 6,501 | 6 |
| Kubelet deadlock | 13,611 | 172 |
| 2 workers | 56 | 2 |
| 3 workers | 15,288 | 6 |
| 4 workers | more than 100,000 | 24 |
| 5 workers | more than 100,000 | 120 |

The smart search also starts some orders that it drops part way, after finding that they repeat earlier work: 68 of them for 5 workers.

## How it is tested

- **Against brute force.** Up to 2,400 random programs are run through both searches. The smart one has to reach every distinct result that brute force reaches, and reach it exactly once.
- **Against real Go.** Random programs also run on real goroutines with the real `sync` package. Everything real Go does has to be among the results Interleave predicts.

```
go test ./...
```

## Limits

- It is for small programs. The number of orders grows very fast when many goroutines use the same lock or channel. Eight goroutines that each take one lock need 40,320 orders, about 4 seconds on a laptop. Nine need more than the default limit of 100,000. Three workers that take three jobs from a queue and send back results need 53,016, and with five jobs they pass the limit too. Test the smallest version that shows the behaviour.
- A program must use Interleave's types. Existing code cannot be tested unchanged.
- An ordinary variable shared between goroutines is invisible to it. A program with a race on one can still get "no failure in any order", so shared data belongs in a `Var`.
- The program must do the same thing when run in the same order. It cannot depend on the clock, random numbers or map order.
- A result of "no failure" covers every order only if the search finished. `Check` fails if a limit was reached first.
- A loop that spins until something changes never ends in some orders, so it always reaches the step limit.
- It assumes sequential consistency. The Go memory model promises this for programs without data races, and races are reported.
- `TryLock` fails only when the lock is held. The memory model also allows it to fail for no reason.
- Contexts, timers and `sync.Cond` are not modelled.

## Related work

- [testing/synctest](https://pkg.go.dev/testing/synctest), in the standard library, runs ordinary Go code with a fake clock and can wait until every goroutine is blocked. It makes tests that depend on time quick and reliable, but does not try different orders.
- [loom](https://github.com/tokio-rs/loom) and [shuttle](https://github.com/awslabs/shuttle) test concurrent Rust, by exhaustive and random search.
- [Coyote](https://github.com/microsoft/coyote) does the same for C#.
- [detest](https://github.com/k1LoW/detest) explores Go programs at the level of databases, HTTP calls and queues.
- [go-dst-kit](https://github.com/prince776/go-dst-kit) simulates a cluster of Go services, including crashes and network faults, from a seed.
- [goscope](https://github.com/LunatikDG/goscope) visualises goroutines and channels in the browser.

## References

1. C. Flanagan, P. Godefroid. [Dynamic partial-order reduction for model checking software](https://www.cs.columbia.edu/~junfeng/17sp-e6121/papers/dpor.pdf). POPL 2005.
2. P. Godefroid. Partial-order methods for the verification of concurrent systems. Springer, 1996.
3. P. Abdulla, S. Aronis, B. Jonsson, K. Sagonas. [Optimal dynamic partial order reduction](https://user.it.uu.se/~parosha/publications/papers/popl2014.pdf). POPL 2014.
4. T. Tu, X. Liu, L. Song, Y. Zhang. [Understanding real-world concurrency bugs in Go](https://songlh.github.io/paper/go-study.pdf). ASPLOS 2019. Several example programs are based on bugs it describes.
5. [The Go memory model](https://go.dev/ref/mem).

## License

[MIT](LICENSE). The gophers are based on the [Go gopher](https://go.dev/blog/gopher) by Renee French, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
