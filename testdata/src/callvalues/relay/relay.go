package relay

import (
	"callvalues/helper"
	"testing"
)

func Wait() { helper.Wait() }

func Run(t *testing.T, f func(*testing.T)) { helper.WrappedRun(t, f) }

func MaybeWait(enabled bool) { helper.MaybeWait(enabled) }

func PrefixBeforeLoop(enabled bool) { helper.PrefixBeforeLoop(enabled) }
