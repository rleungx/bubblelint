package bubblelint

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func TestCallArguments(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), New(nil), "callvalues")
}

func TestTestingEntryNames(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), New(nil), "entrynames")
}
