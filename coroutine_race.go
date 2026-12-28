//go:build race

package interleave

const raceBuild = true

// newCoroutine is the version for go test -race. The race detector never frees
// what it records about a finished iter.Pull (seen in Go 1.25), about 127 KB each,
// so a search would run out of memory. Channels do not have that problem.
func newCoroutine(fn func(yield func() bool)) (next, stop func()) {
	resume := make(chan bool) // false means stop
	paused := make(chan struct{})
	started, finished := false, false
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
					paused <- struct{}{}
					return <-resume
				})
			}()
		} else {
			resume <- run
		}
		<-paused
	}
	return func() { switchTo(true) }, func() { switchTo(false) }
}
