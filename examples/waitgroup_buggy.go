package examples

import "github.com/AR10129/interleave"

func waitGroupBuggy(s *interleave.Sim) {
	sent := interleave.NewAtomic(s, "sent", 0)
	wg := interleave.NewWaitGroup(s, "wg")

	for _, name := range []string{"sender 1", "sender 2"} {
		s.Go(name, func() {
			wg.Add(1)
			sent.Add(1)
			wg.Done()
		})
	}
	wg.Wait()
	s.Assert(sent.Load() == 2, "stopped after %d of 2 messages", sent.Load())
}
