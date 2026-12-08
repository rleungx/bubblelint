package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCallArguments(t *testing.T) {
	if *cliBinary == "" && *golangciBinary == "" {
		t.Skip("run make integration to test call argument protocols")
	}
	root := repositoryRoot(t)
	fixture := filepath.Join(root, "testdata", "src", "callvalues")
	rewrite := func(data []byte) string {
		source := strings.ReplaceAll(string(data), `"callvalues/`, `"example.com/autofix/`)
		return strings.Replace(source, "package callvalues", "package autofix", 1)
	}
	source, err := os.ReadFile(filepath.Join(fixture, "arguments_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := writeAutofixModule(t, rewrite(source))
	for _, name := range []string{"helper/helper.go", "relay/relay.go"} {
		data, err := os.ReadFile(filepath.Join(fixture, name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rewrite(data)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := expectedDiagnostics(t, root, "callvalues", []string{"ST001", "ST002", "ST003"})
	for i := range want {
		want[i].File = "fix_test.go"
	}
	if *cliBinary != "" {
		t.Run("CLI", func(t *testing.T) {
			binary, err := filepath.Abs(*cliBinary)
			if err != nil {
				t.Fatal(err)
			}
			stdout, stderr, exit := runCommand(t, dir, binary, "./...")
			checkAutofixExit(t, exit, 3, stdout, stderr)
			var got []diagnostic
			for _, match := range cliPattern.FindAllStringSubmatch(stdout+stderr, -1) {
				line, _ := strconv.Atoi(match[2])
				column, _ := strconv.Atoi(match[3])
				got = append(got, diagnostic{relativePath(t, dir, match[1]), line, column, match[4]})
			}
			checkDiagnostics(t, got, want, stdout, stderr)
		})
	}
	if *golangciBinary != "" {
		t.Run("golangci-lint", func(t *testing.T) {
			binary, err := filepath.Abs(*golangciBinary)
			if err != nil {
				t.Fatal(err)
			}
			config := writeConfig(t, "", "")
			stdout, stderr, exit := runCommand(t, dir, binary, "run", "--config", config, "--show-stats=false", "--output.json.path=stdout", "--output.text.path=", "./...")
			checkAutofixExit(t, exit, 1, stdout, stderr)
			var result struct {
				Issues []struct {
					FromLinter, Text string
					Pos              struct {
						Filename     string
						Line, Column int
					}
				}
			}
			if err := json.Unmarshal([]byte(stdout), &result); err != nil {
				t.Fatalf("invalid diagnostics: %v\n%s%s", err, stdout, stderr)
			}
			var got []diagnostic
			for _, issue := range result.Issues {
				if issue.FromLinter != "bubblelint" {
					t.Fatalf("unexpected linter: %+v", issue)
				}
				code, _, _ := strings.Cut(issue.Text, ":")
				got = append(got, diagnostic{relativePath(t, dir, issue.Pos.Filename), issue.Pos.Line, issue.Pos.Column, code})
			}
			checkDiagnostics(t, got, want, stdout, stderr)
		})
	}
	// Runtime provides an independent oracle for the safe branch and the
	// concrete panics that wrapper analysis must detect.
	for _, tc := range []struct{ name, panic string }{
		{"TestConstantFalse", ""},
		{"TestLocalCallback", "t.Parallel called inside synctest bubble"},
		{"TestImportedWait", "goroutine is not in a bubble"},
		{"TestImportedCallback", "t.Parallel called inside synctest bubble"},
		{"TestImportedPrefixSafe", ""},
		{"TestImportedPrefix", "goroutine is not in a bubble"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, exit := runCommand(t, dir, "go", "test", "-count=1", "-run", "^"+tc.name+"$", ".")
			wantExit := 0
			if tc.panic != "" {
				wantExit = 1
			}
			checkAutofixExit(t, exit, wantExit, stdout, stderr)
			if tc.panic != "" && !strings.Contains(stdout+stderr, "panic: testing: "+tc.panic) && !strings.Contains(stdout+stderr, "panic: "+tc.panic) {
				t.Fatalf("missing expected panic %q\n%s%s", tc.panic, stdout, stderr)
			}
		})
	}
}
