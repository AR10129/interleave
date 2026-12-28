package examples

import "github.com/AR10129/interleave"

func readLockFixed(s *interleave.Sim) {
	mu := interleave.NewRWMutex(s, "mu")
	size := interleave.NewVar(s, "size", 1)

	lengthLocked := func() int { return size.Load() }

	s.Go("writer", func() {
		mu.Lock()
		size.Store(2)
		mu.Unlock()
	})

	mu.RLock()
	lengthLocked() // the caller holds mu
	mu.RUnlock()
}
