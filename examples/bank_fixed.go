package examples

import "github.com/AR10129/interleave"

func bankFixed(s *interleave.Sim) {
	balance := interleave.NewVar(s, "balance", 100)
	mu := interleave.NewMutex(s, "mu")
	wg := interleave.NewWaitGroup(s, "wg")

	withdraw := func(amount int) {
		defer wg.Done()
		mu.Lock()
		defer mu.Unlock()
		if balance.Load() >= amount {
			balance.Store(balance.Load() - amount)
		}
	}

	wg.Add(2)
	s.Go("alice", func() { withdraw(100) })
	s.Go("bob", func() { withdraw(100) })
	wg.Wait()
	s.Assert(balance.Load() >= 0, "the balance is %d", balance.Load())
}
