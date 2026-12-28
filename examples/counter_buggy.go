package examples

import "github.com/AR10129/interleave"

func counterBuggy(s *interleave.Sim) {
	hits := interleave.NewVar(s, "hits", 0)
	wg := interleave.NewWaitGroup(s, "wg")

	wg.Add(2)
	for _, name := range []string{"handler 1", "handler 2"} {
		s.Go(name, func() {
			hits.Store(hits.Load() + 1)
			wg.Done()
		})
	}
	wg.Wait()
	s.Assert(hits.Load() == 2, "2 requests but %d hits", hits.Load())
}
