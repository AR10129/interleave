package examples

import "github.com/AR10129/interleave"

func closeFixed(s *interleave.Sim) {
	closed := interleave.NewChan[int](s, "closed", 0)
	stopping := interleave.NewAtomic(s, "stopping", 0)

	stop := func() {
		if stopping.CompareAndSwap(0, 1) {
			closed.Close()
		}
	}

	s.Go("client", stop)
	s.Go("server", stop)
}
