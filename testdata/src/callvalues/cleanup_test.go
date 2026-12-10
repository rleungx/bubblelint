package callvalues

import (
	"callvalues/helper"
	"runtime"
	"testing"
	"testing/synctest"
)

func TestSemanticsCleanupCaptureSafe(t *testing.T) {
	flag := true
	t.Cleanup(func() {
		if flag {
			synctest.Wait()
		}
	})
	flag = false
}

func TestSemanticsCleanupCaptureUnsafe(t *testing.T) {
	flag := false
	t.Cleanup(func() {
		if flag {
			synctest.Wait() /* want "ST001:" */
		}
	})
	flag = true
}

func TestSemanticsImportedCleanupCaptureSafe(t *testing.T) { helper.SemanticsCleanupCapture(t, true) }

func TestSemanticsImportedCleanupCaptureUnsafe(t *testing.T) {
	helper.SemanticsCleanupCapture(t, false) // want "ST001:"
}

func TestSemanticsCleanupWritesSafe(t *testing.T) {
	flag := true
	t.Cleanup(func() {
		if flag {
			synctest.Wait()
		}
	})
	t.Cleanup(func() { flag = false })
}

func TestSemanticsCleanupNestedRegistrationSafe(t *testing.T) {
	flag := true
	t.Cleanup(func() {
		if flag {
			synctest.Wait()
		}
	})
	t.Cleanup(func() { t.Cleanup(func() { flag = false }) })
}

func TestSemanticsCleanupRepeatedUnsafe(t *testing.T) {
	flag := true
	cleanup := func() {
		flag = !flag
		if flag {
			synctest.Wait() /* want "ST001:" */
		}
	}
	for range 2 {
		t.Cleanup(cleanup)
	}
}

func TestSemanticsCleanupRepeatedSafe(t *testing.T) {
	flag := true
	cleanup := func() {
		flag = !flag
		if flag {
			synctest.Wait()
		}
	}
	for range 1 {
		t.Cleanup(cleanup)
	}
}

func TestSemanticsCleanupCachedRegistrationSafe(t *testing.T) {
	flag := true
	cleanup := func() {
		if flag {
			synctest.Wait()
		}
	}
	helper.SemanticsRegisterCleanup(t, cleanup)
	t.Cleanup(func() { flag = false })
	helper.SemanticsRegisterCleanup(t, cleanup)
	flag = false
}

func TestSemanticsCleanupConditionalSafe(t *testing.T) {
	flag := true
	if runtime.NumCPU() > 0 {
		t.Cleanup(func() {
			if flag {
				synctest.Wait()
			}
		})
		flag = false
	} else {
		flag = true
	}
}

func TestSemanticsImportedCleanupConditionalSafe(t *testing.T) {
	helper.SemanticsConditionalCleanup(t, runtime.NumCPU() > 0)
}

func TestSemanticsCleanupReturnFrozenSafe(t *testing.T) {
	helper.SemanticsCleanupCapture(t, true)
	helper.SemanticsCleanupCapture(t, true)
}
