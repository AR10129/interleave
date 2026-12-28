// Command interleave runs the example programs.
//
//	interleave                      list the programs
//	interleave bank                 find the bug and print the steps
//	interleave -fixed bank          show that the repaired version has no bug
//	interleave -replay 0,1,2 bank   run one exact order
//	interleave -compare             measure the smart search against brute force
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/AR10129/interleave"
	"github.com/AR10129/interleave/examples"
)

func main() {
	fixed := flag.Bool("fixed", false, "run the repaired version")
	replay := flag.String("replay", "", "run this schedule instead of searching")
	compare := flag.Bool("compare", false, "compare the search strategies on every repaired program")
	limit := flag.Int("limit", 100_000, "with -compare, the most orders to try by brute force")
	flag.Parse()

	switch {
	case *compare:
		compareAll(*limit)
		return
	case flag.NArg() == 0:
		for _, p := range examples.All {
			fmt.Printf("%-13s %s\n", p.ID, p.About)
		}
		return
	}
	p, ok := examples.Find(flag.Arg(0))
	if !ok {
		fmt.Fprintf(os.Stderr, "no program called %q; run interleave without arguments for a list\n", flag.Arg(0))
		os.Exit(2)
	}
	v := p.Buggy
	if *fixed {
		v = p.Fixed
	}
	var r interleave.Report
	if *replay != "" {
		order, err := interleave.ParseSchedule(*replay)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		if r = interleave.Replay(v.Run, order, interleave.Options{}); r.Failure == nil {
			fmt.Println("no failure in this order")
			return
		}
	} else {
		r = interleave.Explore(v.Run, interleave.Options{})
	}
	fmt.Print(r)
	if r.Failure != nil {
		os.Exit(1)
	}
}

func compareAll(limit int) {
	fmt.Printf("%-13s %12s %8s %8s\n", "program", "every order", "smart", "pruned")
	var rows []chan string
	row := func(name string, prog func(*interleave.Sim)) {
		out := make(chan string, 1)
		rows = append(rows, out)
		go func() {
			all := interleave.Explore(prog, interleave.Options{Strategy: interleave.Exhaustive, MaxExecutions: limit})
			smart := interleave.Explore(prog, interleave.Options{})
			count := fmt.Sprint(all.Executions)
			if !all.Complete {
				count = "> " + count
			}
			out <- fmt.Sprintf("%-13s %12s %8d %8d", name, count, smart.Executions, smart.Pruned)
		}()
	}
	for _, p := range examples.All {
		row(p.ID, p.Fixed.Run)
	}
	for n := 2; n <= 5; n++ {
		row(fmt.Sprint(n, " workers"), workers(n))
	}
	for _, out := range rows {
		fmt.Println(<-out)
	}
}

// workers makes n goroutines that each update a counter of their own twice and
// then a shared total under a lock. Only the order of the locks matters, so
// there are n! results however many orders there are.
func workers(n int) func(*interleave.Sim) {
	return func(s *interleave.Sim) {
		mu, total := interleave.NewMutex(s, "mu"), interleave.NewVar(s, "total", 0)
		for i := range n {
			own := interleave.NewAtomic(s, fmt.Sprint("own ", i), 0)
			s.Go(fmt.Sprint("worker ", i), func() {
				own.Add(1)
				own.Add(1)
				mu.Lock()
				total.Store(total.Load() + 1)
				mu.Unlock()
			})
		}
	}
}
