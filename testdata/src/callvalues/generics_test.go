package callvalues

import (
	"callvalues/helper"
	"testing"
	"testing/synctest"
)

func localGenericWidth[T ~uint8 | ~uint16](n int) {
	if T(n) == 0 {
		synctest.Wait() // want "ST001:"
	}
}

func TestSemanticsGenericLocalSafe(t *testing.T)    { localGenericWidth[uint16](256) }
func TestSemanticsGenericLocalUnsafe(t *testing.T)  { localGenericWidth[uint8](256) }
func TestSemanticsGenericImportedSafe(t *testing.T) { helper.SemanticsGenericWidth[uint16](256) }
func TestSemanticsGenericImportedUnsafe(t *testing.T) {
	helper.SemanticsGenericWidth[uint8](256) // want "ST001:"
}
func TestSemanticsGenericRelaySafe(t *testing.T) { helper.SemanticsGenericRelay[uint16](256) }
func TestSemanticsGenericRelayUnsafe(t *testing.T) {
	helper.SemanticsGenericRelay[uint8](256) // want "ST001:"
}
func TestSemanticsGenericAliasSafe(t *testing.T) {
	f := helper.SemanticsGenericWidth[uint16]
	f(256)
}
func TestSemanticsGenericAliasUnsafe(t *testing.T) {
	f := helper.SemanticsGenericWidth[uint8]
	f(256) // want "ST001:"
}
func TestSemanticsGenericReceiverSafe(t *testing.T) { helper.GenericWidth[uint16]{}.Wait(256) }
func TestSemanticsGenericReceiverUnsafe(t *testing.T) {
	helper.GenericWidth[uint8]{}.Wait(256) // want "ST001:"
}
