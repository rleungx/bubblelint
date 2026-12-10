package callvalues

import (
	"callvalues/helper"
	"testing"
	"testing/synctest"
)

func TestSemanticsHelperExitSkipsCleanup(t *testing.T) {
	t.Cleanup(synctest.Wait)
	helper.SemanticsProcessExit()
}

func TestSemanticsCleanupExitSkipsOlder(t *testing.T) {
	t.Cleanup(synctest.Wait)
	t.Cleanup(helper.SemanticsProcessExit)
}

func TestSemanticsHelperSkipStopsCaller(t *testing.T) {
	helper.SemanticsSkip(t)
	synctest.Wait()
}

func TestSemanticsHelperPanicStopsCaller(t *testing.T) {
	helper.SemanticsPanic()
	synctest.Wait()
}

func TestSemanticsRecoveredCallReturns(t *testing.T) {
	helper.SemanticsRecoveredPanic()
	synctest.Wait() // want "ST001:"
}

func TestSemanticsNestedRecoverScope(t *testing.T) {
	helper.SemanticsNestedRecover()
	synctest.Wait()
}
