package callvalues

import (
	"callvalues/helper"
	"callvalues/relay"
	"testing"
	"testing/synctest"
)

func maybeWait(enabled bool) {
	if enabled {
		synctest.Wait()
	}
}

func negate(enabled bool) { maybeWait(!enabled) }

func TestConstantFalse(t *testing.T) {
	maybeWait(false)
	negate(true)
	helper.MaybeWait(false)
	relay.MaybeWait(false)
	helper.Deferred(false)
	helper.Worker(false)
}

func bothValues(enabled bool) {
	if enabled {
		synctest.Wait() // want "ST001:"
	}
}

func TestDifferentArguments(t *testing.T) {
	bothValues(false)
	bothValues(true)
	helper.MaybeWait(true) // want "ST001:"
	relay.MaybeWait(true)  // want "ST001:"
}

func changed(enabled bool) {
	enabled = true
	if enabled {
		synctest.Wait() // want "ST001:"
	}
}

func TestChangedParameter(t *testing.T) { changed(false) }

func run(t *testing.T, f func(*testing.T)) { synctest.Test(t, f) }

func outer(t *testing.T, f func(*testing.T)) { run(t, f) }

func TestLocalCallback(t *testing.T) {
	outer(t, func(bt *testing.T) {
		bt.Parallel() // want "ST003:"
	})
}

func invoke(t *testing.T, f func(*testing.T)) {
	alias := f
	alias(t)
}

func TestDirectCallback(t *testing.T) {
	invoke(t, func(*testing.T) {
		synctest.Wait() // want "ST001:"
	})
}

func TestCapturedParent(t *testing.T) {
	run(t, func(bt *testing.T) {
		t.Cleanup(func() {
			synctest.Wait() // want "ST001:"
		})
		bt.Cleanup(func() { synctest.Wait() })
	})
}

func TestImportedWait(t *testing.T) {
	helper.Wait() // want "ST001:"
	relay.Wait()  // want "ST001:"
	synctest.Test(t, func(bt *testing.T) {
		helper.Wait()
		relay.Wait()
	})
}

func TestImportedCallback(t *testing.T) {
	helper.Run(t, func(bt *testing.T) {
		bt.Parallel() // want "ST003:"
	})
	helper.WrappedRun(t, func(bt *testing.T) {
		bt.Deadline() // want "ST003:"
	})
	relay.Run(t, func(bt *testing.T) {
		bt.Parallel() // want "ST003:"
	})
}

func TestImportedCleanup(t *testing.T) {
	synctest.Test(t, func(bt *testing.T) {
		helper.Cleanup(t, func() {
			synctest.Wait() // want "ST001:"
		})
		helper.Cleanup(bt, func() { synctest.Wait() })
	})
}

func TestImportedNested(t *testing.T) {
	synctest.Test(t, func(bt *testing.T) {
		helper.Run(bt, func(*testing.T) {}) // want "ST002:"
	})
}

func TestImportedDeferAndGo(t *testing.T) {
	helper.Deferred(true) // want "ST001:"
	helper.Worker(true)   // want "ST001:"
}

func call(f func()) { f() }

func TestMethodCallbacks(t *testing.T) {
	synctest.Test(t, func(bt *testing.T) {
		call(
			bt.Parallel, // want "ST003:"
		)
		helper.Call(
			bt.Parallel, // want "ST003:"
		)
		call(t.Parallel)
	})
	run(t,
		(*testing.T).Parallel, // want "ST003:"
	)
	helper.Run(t,
		(*testing.T).Parallel, // want "ST003:"
	)
}

func TestImportedMethods(t *testing.T) {
	var runner helper.Runner
	runner.Run(t, func(bt *testing.T) {
		bt.Parallel() // want "ST003:"
	})
	helper.Runner.Run(runner, t, func(bt *testing.T) {
		bt.Parallel() // want "ST003:"
	})
}

func capturedBoolean(enabled bool) {
	call(func() {
		if enabled {
			synctest.Wait() // want "ST001:"
		}
	})
}

func capturedFalse(enabled bool) {
	call(func() {
		if !enabled {
			synctest.Wait()
		}
	})
}

func TestCapturedBooleans(t *testing.T) {
	capturedBoolean(false)
	capturedBoolean(true)
	capturedFalse(true)
}

func TestImportedPrefix(t *testing.T) {
	helper.PrefixBeforeLoop(true)   // want "ST001:"
	relay.PrefixBeforeLoop(true)    // want "ST001:"
	helper.ZeroDeclaration()        // want "ST001:"
	helper.PrefixBeforeAssignment() // want "ST001:"
	helper.BranchLoop(true)         // want "ST001:"
}

func TestImportedLoopSuffix(t *testing.T) {
	helper.LoopBeforeSuffix(false) // want "ST001:"
}

func TestImportedDeferredBranch(t *testing.T) {
	helper.DeferredBranch(false) // want "ST001:"
}

func TestImportedPrefixSafe(t *testing.T) {
	helper.PrefixBeforeLoop(false)
	relay.PrefixBeforeLoop(false)
	helper.ZeroBoolean()
	helper.ChangedZeroBoolean()
	helper.BranchLoop(false)
	synctest.Test(t, func(*testing.T) {
		helper.PrefixBeforeLoop(true)
		relay.PrefixBeforeLoop(true)
		helper.ZeroDeclaration()
	})
}

// These paths do not return, so calls after them and pending defers must not
// become diagnostics merely because the summary retained a partial body.
func TestImportedUnknownTail(t *testing.T) {
	helper.LoopBeforeSuffix(true)
	helper.DeferredBeforeLoop()
	helper.DeferredBranch(true)
}

func TestImportedControlFlow(t *testing.T) {
	helper.RangeCallback(
		synctest.Wait, // want "ST001:"
	)
	helper.BreakingLoop(
		synctest.Wait, // want "ST001:"
	)
	helper.ConditionalLoop(true,
		synctest.Wait, // want "ST001:"
	)
	helper.DeferredRange(
		synctest.Wait, // want "ST001:"
	)
	helper.DeferredPanic() // want "ST001:"
}

func TestImportedLoopSafe(t *testing.T) {
	helper.ZeroRange(synctest.Wait)
	helper.BreakRange(synctest.Wait)
	helper.ContinueRange(synctest.Wait)
	helper.ReturnRange(synctest.Wait)
	helper.ConditionalLoop(false, synctest.Wait)
}

// Analysis-only paths: neither the suffix nor deferred callbacks can run.
func TestImportedInfinite(t *testing.T) {
	helper.ContinuingLoop(synctest.Wait)
	helper.DeferredInfinite(synctest.Wait)
}

// Analysis only: process exit prevents the older deferred Wait from running.
func TestImportedProcessExit(t *testing.T) {
	helper.ProcessExit()
	helper.DeferredProcessExit()
}
