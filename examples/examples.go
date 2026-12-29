// Package examples holds small programs with a concurrency bug, each next to its
// fix.
package examples

import (
	"embed"
	"strings"

	"github.com/AR10129/interleave"
)

// Program is a buggy program and its repaired version.
type Program struct {
	ID    string
	Title string
	About string
	Want  interleave.FailureKind // what the buggy version does
	Why   string                 // the bug
	Cure  string                 // the fix
	Link  string                 // the original report, if it is a port of a real bug
	Buggy Version
	Fixed Version
}

// Version is one runnable variant with the source it was compiled from.
type Version struct {
	Run       func(*interleave.Sim)
	File      string
	Source    string // the function only
	FirstLine int    // line number of Source within File
}

//go:embed *.go
var files embed.FS

func version(file string, run func(*interleave.Sim)) Version {
	data, err := files.ReadFile(file)
	if err != nil {
		panic(err)
	}
	before, body, _ := strings.Cut(strings.ReplaceAll(string(data), "\r\n", "\n"), "\nfunc ")
	return Version{
		Run: run, File: file,
		Source:    "func " + strings.TrimSpace(body),
		FirstLine: strings.Count(before, "\n") + 2,
	}
}

// All lists the programs in the order the demo shows them.
var All = []Program{
	{
		ID: "bank", Title: "Double withdrawal", Want: interleave.BrokenRule,
		About: "Two people withdraw ₹100 from an account that holds ₹100.",
		Why:   "The check and the withdrawal are each locked, but the lock is released in between. Both checks can pass before either withdrawal. There is no data race, so go test -race has nothing to report.",
		Cure:  "Hold the lock from the check to the withdrawal.",
		Buggy: version("bank_buggy.go", bankBuggy), Fixed: version("bank_fixed.go", bankFixed),
	},
	{
		ID: "counter", Title: "Unprotected counter", Want: interleave.DataRace,
		About: "Two request handlers add one to a shared counter.",
		Why:   "Nothing orders the two updates, so one can overwrite the other.",
		Cure:  "Make the update a single atomic step.",
		Buggy: version("counter_buggy.go", counterBuggy), Fixed: version("counter_fixed.go", counterFixed),
	},
	{
		ID: "philosophers", Title: "Dining philosophers", Want: interleave.Deadlock,
		About: "Three philosophers share three forks, and each needs two to eat.",
		Why:   "If each picks up one fork, everyone waits for a neighbour.",
		Cure:  "Agree on an order: always take the lower-numbered fork first.",
		Buggy: version("philosophers_buggy.go", philosophersBuggy), Fixed: version("philosophers_fixed.go", philosophersFixed),
	},
	{
		ID: "timeout", Title: "Forgotten worker", Want: interleave.Stuck,
		About: "A request returns when its worker answers or when time runs out.",
		Why:   "After a timeout nobody receives the answer, so the worker waits for ever. Kubernetes had this bug.",
		Cure:  "Give the channel room for one answer, so the worker never has to wait.",
		Buggy: version("timeout_buggy.go", timeoutBuggy), Fixed: version("timeout_fixed.go", timeoutFixed),
	},
	{
		ID: "readlock", Title: "Nested read lock", Want: interleave.Deadlock,
		About: "A reader that already holds a read lock calls a helper that takes it again.",
		Why:   "In Go a waiting writer goes ahead of new readers. If one arrives between the two read locks, the writer waits for the reader and the reader waits for the writer.",
		Cure:  "Do not take the read lock twice. Let the helper rely on the caller's lock.",
		Buggy: version("readlock_buggy.go", readLockBuggy), Fixed: version("readlock_fixed.go", readLockFixed),
	},
	{
		ID: "waitgroup", Title: "Late Add", Want: interleave.BrokenRule,
		About: "A shutdown waits for two senders to finish.",
		Why:   "Each sender registers itself after it starts. If Wait runs before that, the count is still zero and it returns at once. etcd had this bug.",
		Cure:  "Call Add before starting the goroutine.",
		Buggy: version("waitgroup_buggy.go", waitGroupBuggy), Fixed: version("waitgroup_fixed.go", waitGroupFixed),
	},
	{
		ID: "close", Title: "Closed twice", Want: interleave.Panic,
		About: "A client and a server both shut a connection down, if it is not down already.",
		Why:   "Both can find the channel open before either closes it, and closing it twice panics. Docker had this bug.",
		Cure:  "Let one atomic step decide who closes it.",
		Buggy: version("close_buggy.go", closeBuggy), Fixed: version("close_fixed.go", closeFixed),
	},
	{
		ID: "kubelet", Title: "Kubelet deadlock", Want: interleave.Deadlock,
		About: "Kubernetes queues a status update for each pod while the pods are being deleted.",
		Why:   "The kubelet waits for room in the queue while it holds a lock. The only goroutine that empties the queue needs that lock when an update fails, so each waits for the other.",
		Cure:  "Do the cleanup in a goroutine of its own, so the queue keeps moving. This is how Kubernetes fixed it.",
		Link:  "https://github.com/kubernetes/kubernetes/pull/10182",
		Buggy: version("kubelet_buggy.go", kubeletBuggy), Fixed: version("kubelet_fixed.go", kubeletFixed),
	},
}

// Find returns the program with the given ID.
func Find(id string) (Program, bool) {
	for _, p := range All {
		if p.ID == id {
			return p, true
		}
	}
	return Program{}, false
}
