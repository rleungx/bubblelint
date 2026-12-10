package bubblelint

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func TestBubbleResourceIsolation(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), New(&Options{Checks: []string{"ST004"}}), "bubbleresources")
}
