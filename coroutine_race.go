//go:build race

package interleave

import "runtime"

const raceBuild = true

// newCoroutine is the version for go test -race. The race detector never frees
// what it records about a finished iter.Pull (seen in Go 1.25), about 127 KB each,
// so a search would run out of memory. Channels do not have that problem.
func newCoroutine(fn func(yield func() bool)) (next, stop func()) {
	resume := make(chan bool) // false means stop
	paused := make(chan struct{})
	started, stopping, finished, returned := false, false, false, false
	switchTo := func(run bool) {
		if finished {
			return
		}
		if !started {
			if !run {
				finished = true
				return
			}
			started = true
			go func() {
				defer func() {
					finished = true
					paused <- struct{}{}
				}()
				fn(func() bool {
					if stopping {
						return false // a deferred call while unwinding
					}
					paused <- struct{}{}
					return <-resume
				})
				returned = true
			}()
		} else {
			stopping = !run
			resume <- run
		}
		<-paused
		if run && finished && !returned {
			runtime.Goexit() // fn called Goexit; pass it on, as iter.Pull does
		}
	}
	return func() { switchTo(true) }, func() { switchTo(false) }
}
