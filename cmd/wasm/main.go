//go:build js && wasm

// Command wasm is the browser build of the engine. It offers two functions to
// JavaScript, both of which return JSON.
package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/AR10129/interleave"
	"github.com/AR10129/interleave/examples"
)

const (
	bruteForceLimit = 7_000
	shownOrders     = 60
)

type version struct {
	Source    string
	FirstLine int
}

type program struct {
	ID, Title, About, Why, Cure, Link string
	Kind                              interleave.FailureKind
	Buggy, Fixed                      version
}

type order struct {
	Goroutines []int
	Failed     bool
}

type result struct {
	Failure    *interleave.Failure
	Schedule   string
	Trace      []interleave.Event // the failing order, or the first one if none fails
	Executions int
	Complete   bool
	Orders     []order // the first orders the smart search tried

	All         int // orders brute force tried
	AllFailed   int
	AllComplete bool
}

func programs(js.Value, []js.Value) any {
	var out []program
	for _, p := range examples.All {
		out = append(out, program{
			p.ID, p.Title, p.About, p.Why, p.Cure, p.Link, p.Want,
			version{p.Buggy.Source, p.Buggy.FirstLine},
			version{p.Fixed.Source, p.Fixed.FirstLine},
		})
	}
	return encode(out)
}

func run(_ js.Value, args []js.Value) any {
	p, ok := examples.Find(args[0].String())
	if !ok {
		return encode(result{})
	}
	prog := p.Buggy.Run
	if args[1].Bool() {
		prog = p.Fixed.Run
	}
	var res result
	var first interleave.Schedule
	r := interleave.Explore(prog, interleave.Options{
		OnExecution: func(o interleave.Schedule, f *interleave.Failure) {
			if first == nil {
				first = o
			}
			if len(res.Orders) < shownOrders {
				gs := make([]int, len(o))
				for i, c := range o {
					gs[i] = c.G
				}
				res.Orders = append(res.Orders, order{gs, f != nil})
			}
		},
	})
	res.Executions, res.Complete, res.Failure = r.Executions, r.Complete, r.Failure
	if r.Failure != nil {
		res.Trace, res.Schedule = r.Failure.Trace, r.Failure.Schedule.String()
	} else {
		res.Trace, res.Schedule = interleave.Replay(prog, first, interleave.Options{}).Trace, first.String()
	}
	all := interleave.Explore(prog, interleave.Options{
		Strategy: interleave.Exhaustive, CountFailures: true, MaxExecutions: bruteForceLimit,
	})
	res.All, res.AllFailed, res.AllComplete = all.Executions, all.Failures, all.Complete
	return encode(res)
}

func encode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func main() {
	js.Global().Set("interleavePrograms", js.FuncOf(programs))
	js.Global().Set("interleaveRun", js.FuncOf(run))
	js.Global().Call("interleaveReady")
	select {}
}
