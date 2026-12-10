package callvalues

import (
	"callvalues/helper"
	"testing"
	"testing/synctest"
)

// These safe and unsafe paths are also executed as independent runtime oracles.
func TestPrecisionConvertFalse(t *testing.T) {
	helper.PrecisionConvert(false)
}
func TestPrecisionConvertTrue(t *testing.T) {
	helper.PrecisionConvert(true) // want "ST001:"
}
func TestPrecisionRangeZero(t *testing.T) {
	helper.PrecisionRangeCount(0)
}
func TestPrecisionRangeOne(t *testing.T) {
	helper.PrecisionRangeCount(1) // want "ST001:"
}
func TestPrecisionSwitchFalse(t *testing.T) {
	helper.PrecisionSwitchBool(false)
}
func TestPrecisionSwitchTrue(t *testing.T) {
	helper.PrecisionSwitchBool(true) // want "ST001:"
}
func TestPrecisionSetup(t *testing.T) {
	helper.PrecisionSetup() // want "ST001:"
}
func TestPrecisionMultiAssign(t *testing.T) {
	helper.PrecisionMultiAssign() // want "ST001:"
}
func TestPrecisionMultiZero(t *testing.T) {
	helper.PrecisionMultiZero() // want "ST001:"
}
func TestPrecisionReassignFalse(t *testing.T) {
	helper.PrecisionReassignFalse()
}
func TestPrecisionReassignTrue(t *testing.T) {
	helper.PrecisionReassignTrue() // want "ST001:"
}
func TestPrecisionLocalZero(t *testing.T) {
	var enabled bool
	if enabled {
		synctest.Wait()
	}
}
func TestPrecisionLocalConvertedFalse(t *testing.T) {
	enabled := false
	if bool(enabled) {
		synctest.Wait()
	}
}
func TestPrecisionLocalReassignFalse(t *testing.T) {
	enabled := true
	enabled = false
	if enabled {
		synctest.Wait()
	}
}
func TestPrecisionLocalReassignTrue(t *testing.T) {
	enabled := false
	enabled = true
	if enabled {
		synctest.Wait() // want "ST001:"
	}
}
func TestPrecisionLocalForZero(t *testing.T) {
	for i := 0; i < 0; i++ {
		synctest.Wait()
	}
}
func TestPrecisionLocalForOne(t *testing.T) {
	for i := 0; i < 1; i++ {
		synctest.Wait() // want "ST001:"
	}
}
