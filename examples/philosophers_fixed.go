package examples

import (
	"fmt"

	"github.com/AR10129/interleave"
)

func philosophersFixed(s *interleave.Sim) {
	forks := make([]*interleave.Mutex, 3)
	for i := range forks {
		forks[i] = interleave.NewMutex(s, fmt.Sprint("fork ", i+1))
	}
	wg := interleave.NewWaitGroup(s, "wg")

	wg.Add(3)
	for i, name := range []string{"plato", "kant", "hume"} {
		// Everybody takes the lower-numbered fork first.
		first, second := forks[min(i, (i+1)%3)], forks[max(i, (i+1)%3)]
		s.Go(name, func() {
			first.Lock()
			second.Lock()
			second.Unlock()
			first.Unlock()
			wg.Done()
		})
	}
	wg.Wait()
}
