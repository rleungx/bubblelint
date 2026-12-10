package helper

import (
	"context"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"unsafe"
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

func RangeCallback(f func()) {
	for range 2 {
		f()
	}
}

func ZeroRange(f func()) {
	for range 0 {
		f()
	}
}

func BreakRange(f func()) {
	for range 1 {
		break
		f()
	}
}

func ContinueRange(f func()) {
	for range 1 {
		continue
		f()
	}
}

func ReturnRange(f func()) {
	for range 1 {
		return
	}
	f()
}

func BreakingLoop(f func()) {
	for {
		break
	}
	f()
}

func ContinuingLoop(f func()) {
	for {
		continue
	}
	f()
}

func ConditionalLoop(enabled bool, f func()) {
	for enabled {
		f()
		break
	}
}

func DeferredRange(f func()) {
	for range 1 {
		defer f()
	}
}

func DeferredInfinite(f func()) {
	for {
		defer f()
	}
}

func DeferredPanic() { defer Wait(); panic("runs defers") }

func ProcessExit() { defer Wait(); os.Exit(0) }

func DeferredProcessExit() { defer Wait(); defer os.Exit(0) }

type PrecisionEnabled bool

func PrecisionConvert(enabled PrecisionEnabled) {
	if bool(enabled) {
		synctest.Wait()
	}
}
func PrecisionRangeCount(count int) {
	for range count {
		synctest.Wait()
	}
}
func PrecisionSwitchBool(enabled bool) {
	switch enabled {
	case true:
		synctest.Wait()
	}
}
func PrecisionSetup() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = ctx
	synctest.Wait()
}
func PrecisionMultiAssign() {
	enabled, f := true, synctest.Wait
	if enabled {
		f()
	}
}
func PrecisionMultiZero() { var a, b int; _ = a; _ = b; synctest.Wait() }
func PrecisionReassignFalse() {
	enabled := true
	enabled = false
	if enabled {
		synctest.Wait()
	}
}
func PrecisionReassignTrue() {
	enabled := false
	enabled = true
	if enabled {
		synctest.Wait()
	}
}

func SemanticsIntDivide(n int) {
	if n/2 == -1 {
		synctest.Wait()
	}
}
func SemanticsInt8Wrap(n int8) {
	if n+1 == -128 {
		synctest.Wait()
	}
}
func SemanticsUint8Wrap(n uint8) {
	if n+1 == 0 {
		synctest.Wait()
	}
}
func SemanticsFloatCalc(n float64) {
	if n-0.1 == 0.2 {
		synctest.Wait()
	}
}
func SemanticsFloatTrunc(n float64) {
	if int(n) == 1 {
		synctest.Wait()
	}
}
func SemanticsComplexCalc(n complex128) {
	if n+1i == complex(1, 2) {
		synctest.Wait()
	}
}
func SemanticsSnapshot(flag bool) {
	old := flag
	flag = false
	if old {
		synctest.Wait()
	}
}
func SemanticsSwap(a, b bool) {
	a, b = b, a
	if a {
		synctest.Wait()
	}
}
func SemanticsMaybeWait(flag bool) {
	if flag {
		synctest.Wait()
	}
}
func SemanticsDeferValue(flag bool) { defer SemanticsMaybeWait(flag); flag = !flag }
func SemanticsDeferClosure(flag bool) {
	defer func() {
		if flag {
			synctest.Wait()
		}
	}()
	flag = !flag
}
func SemanticsVariadic(values ...int) {
	for range values {
		synctest.Wait()
	}
}
func SemanticsSlice(values []int) {
	for range values {
		synctest.Wait()
	}
}
func SemanticsStringRange(value string) {
	for range value {
		synctest.Wait()
	}
}
func SemanticsMinMax(n int) {
	if min(n, 0) > 0 {
		synctest.Wait()
	}
}
func SemanticsRealPart(n complex128) {
	if real(n) == 2 {
		synctest.Wait()
	}
}

func SemanticsDeferredReferenceBranch(enabled bool) {
	var flag bool
	defer func() {
		if flag {
			synctest.Wait()
		}
	}()
	if enabled {
		flag = true
		return
	}
	flag = false
}

func SemanticsReferenceCache() {
	flag := false
	fn := func() {
		if flag {
			synctest.Wait()
		}
	}
	for range 2 {
		Call(fn)
		flag = !flag
	}
}

func SemanticsWaitInt() int { synctest.Wait(); return 0 }

func SemanticsCountedLoop() {
	for i := 0; i < 100; i++ {
		_ = i
	}
	synctest.Wait()
}

func RegisterFuzz(f *testing.F, callback func(*testing.T, int)) { f.Fuzz(callback) }

func SemanticsGenericWidth[T ~uint8 | ~uint16](n int) {
	if T(n) == 0 {
		synctest.Wait()
	}
}

func SemanticsGenericRelay[T ~uint8 | ~uint16](n int) { SemanticsGenericWidth[T](n) }

func SemanticsCaptureWrite(enabled bool) {
	flag := !enabled
	set := func() { flag = enabled }
	Call(set)
	if flag {
		synctest.Wait()
	}
}

func SemanticsCleanupCapture(t *testing.T, flag bool) {
	t.Cleanup(func() {
		if flag {
			synctest.Wait()
		}
	})
	flag = !flag
}

func SemanticsRegisterCleanup(t *testing.T, callback func()) { t.Cleanup(callback) }

func SemanticsProcessExit()      { os.Exit(7) }
func SemanticsSkip(t *testing.T) { t.SkipNow() }
func SemanticsPanic()            { panic("store helper panic") }
func SemanticsRecoveredPanic() {
	defer func() { recover() }()
	panic("store helper panic")
}
func SemanticsNestedRecover() {
	defer func() { SemanticsRecoveredPanic() }()
	panic("outer-store-panic")
}

func SemanticsChoose(flag bool, assign func(func())) {
	if flag {
		assign(synctest.Wait)
	} else {
		assign(func() {})
	}
}

func SemanticsChooseSafe(flag bool, assign func(func())) {
	if flag {
		assign(func() {})
	} else {
		assign(func() {})
	}
}

func SemanticsConditionalCleanup(t *testing.T, enabled bool) {
	flag := true
	if enabled {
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

type GenericWidth[T ~uint8 | ~uint16] struct{}

func (GenericWidth[T]) Wait(n int) {
	if T(n) == 0 {
		synctest.Wait()
	}
}

func semanticsWaitTyped[T any]() T           { synctest.Wait(); var zero T; return zero }
func SemanticsGenericSizeof[T any]() uintptr { return unsafe.Sizeof(semanticsWaitTyped[T]()) }
