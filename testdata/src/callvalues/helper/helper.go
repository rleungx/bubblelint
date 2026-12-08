package helper

import (
	"sync"
	"testing"
	"testing/synctest"
)

func Wait() { synctest.Wait() }

func MaybeWait(enabled bool) {
	alias := enabled
	if !alias {
		return
	}
	synctest.Wait()
}

func Run(t *testing.T, f func(*testing.T)) { synctest.Test(t, f) }

func WrappedRun(t *testing.T, f func(*testing.T)) {
	synctest.Test(t, func(bt *testing.T) { f(bt) })
}

func Call(f func()) { f() }

func Cleanup(t *testing.T, f func()) { t.Cleanup(f) }

func Deferred(enabled bool) {
	if enabled {
		defer Wait()
	}
}

func Worker(enabled bool) {
	if enabled {
		go Wait()
	}
}

type Runner struct{}

func (Runner) Run(t *testing.T, f func(*testing.T)) { Run(t, f) }

// The Wait preceding a typical worker-loop helper must survive an unresolved tail.
func PrefixBeforeLoop(enabled bool) {
	if !enabled {
		return
	}
	synctest.Wait()
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done() }()
	}
	wg.Wait()
}

func ZeroDeclaration() {
	var wg sync.WaitGroup
	synctest.Wait()
	wg.Wait()
}

func ZeroBoolean() {
	var enabled bool
	if enabled {
		synctest.Wait()
	}
}

func PrefixBeforeAssignment() {
	synctest.Wait()
	var enabled bool
	enabled = true
	if enabled {
		synctest.Wait()
	}
}

func ChangedZeroBoolean() {
	var enabled bool
	enabled = false
	if enabled {
		synctest.Wait()
	}
}

func BranchLoop(enabled bool) {
	if enabled {
		synctest.Wait()
		for {
		}
	} else {
		var wg sync.WaitGroup
		wg.Wait()
	}
}

func LoopBeforeSuffix(enabled bool) {
	if enabled {
		for {
		}
	}
	synctest.Wait()
}

func DeferredBeforeLoop() {
	defer synctest.Wait()
	for {
	}
}

func DeferredBranch(enabled bool) {
	defer synctest.Wait()
	if enabled {
		for {
		}
	}
}
