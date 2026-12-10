package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBubbleResources(t *testing.T) {
	if *cliBinary == "" && *golangciBinary == "" {
		t.Skip("run make integration to test bubble resource isolation")
	}
	root := repositoryRoot(t)
	source, err := os.ReadFile(filepath.Join(root, "testdata/src/bubbleresources/resources_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(source), "package bubbleresources", "package autofix")
	text = strings.ReplaceAll(text, `"resourcehelper"`, `"example.com/autofix/resourcehelper"`)
	want := strings.Count(text, `// want "ST004:"`)
	// Plugin text output includes source snippets; omit annotations from them.
	text = strings.ReplaceAll(text, `// want "ST004:"`, "")
	dir, _ := writeAutofixModule(t, text)
	helper, err := os.ReadFile(filepath.Join(root, "testdata/src/resourcehelper/helper.go"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "resourcehelper"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "resourcehelper/helper.go"), helper, 0600); err != nil {
		t.Fatal(err)
	}
	for _, driver := range []autofixDriver{
		{name: "CLI", binary: *cliBinary},
		{name: "golangci-lint", binary: *golangciBinary, golangci: true},
	} {
		t.Run(driver.name, func(t *testing.T) {
			if driver.binary == "" {
				t.Skip("binary not supplied")
			}
			driver.binary, err = filepath.Abs(driver.binary)
			if err != nil {
				t.Fatal(err)
			}
			stdout, stderr, exit := driver.runChecks(t, dir, false, nil, "")
			wantExit := 3
			if driver.golangci {
				wantExit = 1
			}
			checkAutofixExit(t, exit, wantExit, stdout, stderr)
			if got := strings.Count(stdout+stderr, "ST004:"); got != want {
				t.Fatalf("got %d isolation diagnostics, want %d\n%s%s", got, want, stdout, stderr)
			}
			stdout, stderr, exit = driver.runChecks(t, dir, false, []string{"ST001", "ST002", "ST003"}, "")
			checkAutofixExit(t, exit, 0, stdout, stderr)
		})
	}
	for _, name := range []string{
		"TestCloseOutside", "TestSendOutside", "TestReceiveOutside", "TestSelectOutside",
		"TestRangeOutside", "TestSiblingBubbles", "TestTimerStop", "TestTimerReset",
		"TestTickerStop", "TestTickerReset", "TestAfterChannel", "TestTickChannel",
		"TestFreshTimerChannel", "TestConvertedAlias", "TestLocalHelper", "TestImportedHelper",
		"TestImportedRunner", "TestImportedProtocol", "TestImportedTimer", "TestDeferredClose",
		"TestOuterCleanup", "TestTimerMethodValue", "TestTimerMethodExpression",
		"TestImportedSend", "TestImportedReceive", "TestImportedDefer", "TestImportedSiblingBubbles",
		"TestAfterFuncStop", "TestImportedRange",
	} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, exit := runCommand(t, dir, "go", "test", "-count=1", "-timeout=10s", "-run", "^"+name+"$", ".")
			checkAutofixExit(t, exit, 1, stdout, stderr)
			if !strings.Contains(stdout+stderr, "from outside bubble") {
				t.Fatalf("expected the runtime's bubble isolation error\n%s%s", stdout, stderr)
			}
		})
	}
	t.Run("legal-operations", func(t *testing.T) {
		stdout, stderr, exit := runCommand(t, dir, "go", "test", "-race", "-count=1", "-timeout=30s", "-run", "^TestSafe", ".")
		checkAutofixExit(t, exit, 0, stdout, stderr)
	})
}
