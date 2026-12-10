package callvalues

import (
	"callvalues/helper"
	"testing"
	"testing/synctest"
	"unsafe"
)

type semanticsDone func()

func TestSemanticsLocalCountedLoop(t *testing.T) {
	for i := 0; i < 5000; i++ {
		_ = i
	}
	synctest.Wait() // want "ST001:"
}

func TestSemanticsImportedCountedLoop(t *testing.T) {
	helper.SemanticsCountedLoop() // want "ST001:"
}

func TestSemanticsIntDivideSafe(t *testing.T) {
	helper.SemanticsIntDivide(3)
}
func TestSemanticsIntDivideUnsafe(t *testing.T) {
	helper.SemanticsIntDivide(-3) // want "ST001:"
}
func TestSemanticsInt8Safe(t *testing.T) {
	helper.SemanticsInt8Wrap(126)
}
func TestSemanticsInt8Unsafe(t *testing.T) {
	helper.SemanticsInt8Wrap(127) // want "ST001:"
}
func TestSemanticsUint8Safe(t *testing.T) {
	helper.SemanticsUint8Wrap(254)
}
func TestSemanticsUint8Unsafe(t *testing.T) {
	helper.SemanticsUint8Wrap(255) // want "ST001:"
}
func TestSemanticsFloatCalcSafe(t *testing.T) {
	helper.SemanticsFloatCalc(0.3)
}
func TestSemanticsFloatCalcRoundedSafe(t *testing.T) {
	helper.SemanticsFloatCalc(0.1 + 0.2)
}
func TestSemanticsFloatTruncSafe(t *testing.T) {
	helper.SemanticsFloatTrunc(2.9)
}
func TestSemanticsFloatTruncUnsafe(t *testing.T) {
	helper.SemanticsFloatTrunc(1.9) // want "ST001:"
}
func TestSemanticsComplexSafe(t *testing.T) {
	helper.SemanticsComplexCalc(2 + 1i)
}
func TestSemanticsComplexUnsafe(t *testing.T) {
	helper.SemanticsComplexCalc(1 + 1i) // want "ST001:"
}
func TestSemanticsSnapshotSafe(t *testing.T) {
	helper.SemanticsSnapshot(false)
}
func TestSemanticsSnapshotUnsafe(t *testing.T) {
	helper.SemanticsSnapshot(true) // want "ST001:"
}
func TestSemanticsSwapSafe(t *testing.T) {
	helper.SemanticsSwap(true, false)
}
func TestSemanticsSwapUnsafe(t *testing.T) {
	helper.SemanticsSwap(false, true) // want "ST001:"
}
func TestSemanticsDeferredValueSafe(t *testing.T) {
	helper.SemanticsDeferValue(false)
}
func TestSemanticsDeferredValueUnsafe(t *testing.T) {
	helper.SemanticsDeferValue(true) // want "ST001:"
}
func TestSemanticsDeferredClosureSafe(t *testing.T) {
	helper.SemanticsDeferClosure(true)
}
func TestSemanticsDeferredClosureUnsafe(t *testing.T) {
	helper.SemanticsDeferClosure(false) // want "ST001:"
}
func TestSemanticsVariadicEmpty(t *testing.T) {
	helper.SemanticsVariadic()
}
func TestSemanticsVariadicZero(t *testing.T) {
	helper.SemanticsVariadic(0) // want "ST001:"
}
func TestSemanticsVariadicOne(t *testing.T) {
	helper.SemanticsVariadic(1) // want "ST001:"
}
func TestSemanticsSliceEmpty(t *testing.T) {
	helper.SemanticsSlice([]int{})
}
func TestSemanticsSliceNil(t *testing.T) {
	helper.SemanticsSlice(nil)
}
func TestSemanticsSliceOne(t *testing.T) {
	helper.SemanticsSlice([]int{1}) // want "ST001:"
}
func TestSemanticsStringEmpty(t *testing.T) {
	helper.SemanticsStringRange("")
}
func TestSemanticsStringRune(t *testing.T) {
	helper.SemanticsStringRange("字") // want "ST001:"
}
func TestSemanticsMinMax(t *testing.T) {
	helper.SemanticsMinMax(4)
}
func TestSemanticsRealPartSafe(t *testing.T) {
	helper.SemanticsRealPart(1 + 2i)
}
func TestSemanticsRealPartUnsafe(t *testing.T) {
	helper.SemanticsRealPart(2 + 2i) // want "ST001:"
}
func TestSemanticsLocalDeferValueSafe(t *testing.T) {
	flag := false
	defer helper.SemanticsMaybeWait(flag)
	flag = true
	_ = flag
}
func TestSemanticsLocalDeferValueUnsafe(t *testing.T) {
	flag := true
	defer helper.SemanticsMaybeWait(flag) // want "ST001:"
	flag = false
	_ = flag
}
func TestSemanticsLocalDeferredClosureSafe(t *testing.T) {
	flag := true
	defer func() {
		if flag {
			synctest.Wait()
		}
	}()
	flag = false
}
func TestSemanticsLocalSnapshotUnsafe(t *testing.T) {
	flag := true
	old := flag
	flag = false
	if old {
		synctest.Wait() // want "ST001:"
	}
}
func TestSemanticsLocalSwapSafe(t *testing.T) {
	a, b := true, false
	a, b = b, a
	if a {
		synctest.Wait()
	}
}
func TestSemanticsLocalEmptySlice(t *testing.T) {
	var values []int
	for range values {
		synctest.Wait()
	}
}
func TestSemanticsLocalNilMap(t *testing.T) {
	var values map[int]int
	for range values {
		synctest.Wait()
	}
}
func TestSemanticsNamedFunctionInside(t *testing.T) {
	fn := semanticsDone(synctest.Wait)
	synctest.Test(t, func(*testing.T) { fn() })
}
func TestSemanticsNamedFunctionOutside(t *testing.T) {
	fn := semanticsDone(synctest.Wait)
	fn() // want "ST001:"
}

func TestSemanticsCleanupOwnerMutation(t *testing.T) {
	cleanupBeforeMutation(t)
}

func cleanupBeforeMutation(t *testing.T) {
	t.Cleanup(
		synctest.Wait, // want "ST001:"
	)
	t = nil
}

func TestSemanticsDeferredBranchSafe(t *testing.T) {
	helper.SemanticsDeferredReferenceBranch(false)
}

func TestSemanticsDeferredBranchUnsafe(t *testing.T) {
	helper.SemanticsDeferredReferenceBranch(true) // want "ST001:"
}

func TestSemanticsReferenceCache(t *testing.T) {
	helper.SemanticsReferenceCache() // want "ST001:"
}

func TestSemanticsUnevaluatedOperands(t *testing.T) {
	_ = unsafe.Sizeof(helper.SemanticsWaitInt())
	_ = unsafe.Alignof(helper.SemanticsWaitInt())
	_ = helper.SemanticsGenericSizeof[int]()
}
