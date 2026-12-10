package reflectedhelper

import (
	"testing"
	"testing/synctest"
)

type Suite struct{}

func (Suite) Setup(*testing.T)    {}
func (Suite) Teardown(*testing.T) {}
func (Suite) TestWait(*testing.T) { synctest.Wait() }
