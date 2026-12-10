package entrynames

import (
	"testing"
	"testing/synctest"
)

// Malformed names are excluded by test discovery; go vet rejects them. Keep
// them in this static-only fixture, outside executable runtime controls.
func Testlowercase(t *testing.T)      { synctest.Wait() }
func Benchmarklowercase(b *testing.B) { synctest.Wait() }
func Fuzzlowercase(f *testing.F)      { synctest.Wait() }

func Example_documentationOnly() { synctest.Wait() }

func TestValid(t *testing.T) {
	synctest.Wait() // want "ST001:"
}
