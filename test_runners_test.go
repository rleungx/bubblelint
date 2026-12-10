package bubblelint

import (
	"golang.org/x/tools/go/analysis/analysistest"
	"strings"
	"testing"
)

func TestReflectedTestRunners(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), New(&Options{Checks: []string{"all"}, TestRunners: []string{"testframework.Run"}}), "reflectedtests")
}

func TestRunnerConfiguration(t *testing.T) {
	options := &Options{TestRunners: []string{"example.com/tests.Run"}}
	a := New(options)
	options.TestRunners[0] = "invalid"
	if got := a.Flags.Lookup("test-runners").Value.String(); got != "example.com/tests.Run" {
		t.Fatalf("caller changed runner configuration: %s", got)
	}
	b := New(nil)
	if got := b.Flags.Lookup("test-runners").Value.String(); got != grpcTestRunner {
		t.Fatalf("default runner = %s", got)
	}
	if err := a.Flags.Set("test-runners", ""); err != nil {
		t.Fatal(err)
	}
	if got := b.Flags.Lookup("test-runners").Value.String(); got != grpcTestRunner {
		t.Fatal("runner settings are shared")
	}
	if got := New(&Options{TestRunners: []string{}}).Flags.Lookup("test-runners").Value.String(); got != "" {
		t.Fatal("empty runner list must disable runners")
	}
	for _, value := range []string{"", "Run", ".Run", "example.com/tests.", "example.com/tests.123", "example.com/tests._", "example.com//tests.Run", "example.com/tests.Run,other.Run", "example.com/tests.Run Extra"} {
		invalid := Options{TestRunners: []string{value}}
		if err := invalid.Validate(); err == nil || !strings.Contains(err.Error(), "test-runners:") {
			t.Errorf("invalid runner %q: %v", value, err)
		}
		broken := New(&invalid)
		if _, err := broken.Run(nil); err == nil {
			t.Fatalf("invalid runner %q did not fail before analysis", value)
		}
		if err := broken.Flags.Set("test-runners", ""); err != nil {
			t.Fatal(err)
		}
		if err := broken.Flags.Set("checks", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := broken.Run(nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Flags.Set("test-runners", "bad"); err == nil {
		t.Fatal("invalid flag accepted")
	}
	if got := b.Flags.Lookup("test-runners").Value.String(); got != grpcTestRunner {
		t.Fatal("invalid flag changed runner configuration")
	}
}
