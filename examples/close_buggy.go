package examples

import "github.com/AR10129/interleave"

func closeBuggy(s *interleave.Sim) {
	closed := interleave.NewChan[int](s, "closed", 0)

	stop := func() {
		if interleave.TrySelect(closed.OnRecv(nil)) == -1 {
			closed.Close() // not closed a moment ago
		}
	}

	s.Go("client", stop)
	s.Go("server", stop)
}
