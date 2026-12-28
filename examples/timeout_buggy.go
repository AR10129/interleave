package examples

import "github.com/AR10129/interleave"

func timeoutBuggy(s *interleave.Sim) {
	result := interleave.NewChan[string](s, "result", 0)
	timeout := interleave.NewChan[int](s, "timeout", 1)

	s.Go("worker", func() { result.Send("ok") })
	s.Go("timer", func() { timeout.Send(1) })

	interleave.Select(
		result.OnRecv(nil),
		timeout.OnRecv(nil), // give up and return
	)
}
