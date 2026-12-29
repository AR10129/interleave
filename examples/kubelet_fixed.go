package examples

import "github.com/AR10129/interleave"

func kubeletFixed(s *interleave.Sim) {
	mu := interleave.NewMutex(s, "mu")
	cached := interleave.NewVar(s, "cached", 0) // statuses held
	updates := interleave.NewChan[string](s, "updates", 1)
	pods := []string{"web", "db", "cache"}

	setPodStatus := func(pod string) {
		mu.Lock()
		cached.Store(cached.Load() + 1)
		updates.Send(pod) // waits if full
		mu.Unlock()
	}
	deletePodStatus := func() {
		mu.Lock()
		cached.Store(cached.Load() - 1)
		mu.Unlock()
	}
	syncBatch := func() {
		updates.Recv()
		// The pod is gone, so the update fails.
		s.Go("cleanup", deletePodStatus)
	}

	s.Go("syncer", func() {
		for range pods {
			syncBatch()
		}
	})
	for _, pod := range pods {
		setPodStatus(pod)
	}
}
