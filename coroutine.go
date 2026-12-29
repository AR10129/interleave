//go:build !race

package interleave

import "iter"

const raceBuild = false

// newCoroutine prepares fn to run in turns with its caller. next runs it until
// it calls yield or returns. stop ends it, by making yield return false; if fn
// has not started, it never will.
//
// Switching this way avoids the Go scheduler and is several times faster than
// passing control over channels.
func newCoroutine(fn func(yield func() bool)) (next, stop func()) {
	resume, unwind := iter.Pull(func(yield func(struct{}) bool) {
		fn(func() bool { return yield(struct{}{}) })
	})
	return func() { resume() }, func() {
		// A goroutine that is stopped ends with Goexit, which iter.Pull repeats
		// in the caller of stop. Let it end a throwaway goroutine.
		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			unwind()
		}()
		<-stopped
	}
}
