package callvalues

import (
	"callvalues/helper"
	"os"
	"testing"
	"testing/synctest"
)

func BenchmarkEntry(b *testing.B) {
	b.Run("outside", func(b *testing.B) {
		synctest.Wait() // want "ST001:"
	})
}

func FuzzEntry(f *testing.F) {
	f.Add(1)
	helper.RegisterFuzz(f, func(t *testing.T, n int) {
		synctest.Wait() // want "ST001:"
	})
}

func Example_entry() {
	synctest.Wait() // want "ST001:"
	// Output:
}

func Example_documentationOnly() {
	synctest.Wait()
}

func TestMain(m *testing.M) {
	if os.Getenv("BUBBLELINT_TEST_MAIN") == "1" {
		synctest.Wait() // want "ST001:"
	}
	os.Exit(m.Run())
}
