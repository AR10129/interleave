package examples

import "github.com/AR10129/interleave"

func readLockBuggy(s *interleave.Sim) {
	mu := interleave.NewRWMutex(s, "mu")
	size := interleave.NewVar(s, "size", 1)

	length := func() int {
		mu.RLock()
		defer mu.RUnlock()
		return size.Load()
	}

	s.Go("writer", func() {
		mu.Lock()
		size.Store(2)
		mu.Unlock()
	})

	mu.RLock()
	length() // read-locks mu a second time
	mu.RUnlock()
}
