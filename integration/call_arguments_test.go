package integration

import (
	"encoding/json"
	"io/fs"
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
	err = filepath.WalkDir(fixture, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		name, err := filepath.Rel(fixture, path)
		if err != nil {
			return err
		}
		if name == "arguments_test.go" {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		destination := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
			return err
		}
		return os.WriteFile(destination, []byte(rewrite(data)), 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}

	want := expectedDiagnostics(t, root, "callvalues", []string{"ST001", "ST002", "ST003"})
	for i := range want {
		if filepath.Base(want[i].File) == "arguments_test.go" {
			want[i].File = "fix_test.go"
		} else {
			want[i].File = filepath.Base(want[i].File)
		}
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
		{"TestSemanticsChoiceUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsChoiceSafe", ""},
		{"TestSemanticsRetainedChoiceUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsRetainedChoiceSafe", ""},
		{"TestSemanticsImportedChoiceUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsImportedChoiceSafe", ""},
		{"TestSemanticsDeferredChoiceUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsCleanupChoiceUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsOwnerChoiceUnsafe", "t.Parallel called inside synctest bubble"},
		{"TestSemanticsOwnerChoiceSafe", ""},
		{"TestSemanticsHelperSkipStopsCaller", ""},
		{"TestSemanticsHelperPanicStopsCaller", "store helper panic"},
		{"TestSemanticsRecoveredCallReturns", "goroutine is not in a bubble"},
		{"TestSemanticsNestedRecoverScope", "outer-store-panic"},
		{"TestImportedLoopSuffix", "goroutine is not in a bubble"},
		{"TestImportedDeferredBranch", "goroutine is not in a bubble"},
		{"TestSemanticsCleanupConditionalSafe", ""},
		{"TestSemanticsImportedCleanupConditionalSafe", ""},
		{"TestSemanticsCleanupReturnFrozenSafe", ""},
		{"TestSemanticsConcurrentWriteUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsCleanupCaptureSafe", ""},
		{"TestSemanticsCleanupCaptureUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsImportedCleanupCaptureSafe", ""},
		{"TestSemanticsImportedCleanupCaptureUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsCleanupWritesSafe", ""},
		{"TestSemanticsCleanupNestedRegistrationSafe", ""},
		{"TestSemanticsCleanupRepeatedUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsCleanupRepeatedSafe", ""},
		{"TestSemanticsCleanupCachedRegistrationSafe", ""},
		{"TestSemanticsCaptureWriteSafe", ""},
		{"TestSemanticsCaptureWriteUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsImportedCaptureWriteSafe", ""},
		{"TestSemanticsImportedCaptureWriteUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsCaptureCachedToggle", "goroutine is not in a bubble"},
		{"TestSemanticsCaptureSiblingBranches", ""},
		{"TestSemanticsCaptureDeferredWriteSafe", ""},
		{"TestSemanticsGenericLocalSafe", ""},
		{"TestSemanticsGenericLocalUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsGenericImportedSafe", ""},
		{"TestSemanticsGenericImportedUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsGenericRelaySafe", ""},
		{"TestSemanticsGenericRelayUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsGenericAliasSafe", ""},
		{"TestSemanticsGenericAliasUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsGenericReceiverSafe", ""},
		{"TestSemanticsGenericReceiverUnsafe", "goroutine is not in a bubble"},
		{"BenchmarkEntry", "goroutine is not in a bubble"},
		{"FuzzEntry", "goroutine is not in a bubble"},
		{"Example_entry", "goroutine is not in a bubble"},
		{"TestMain", "goroutine is not in a bubble"},
		{"TestSemanticsLocalCountedLoop", "goroutine is not in a bubble"},
		{"TestSemanticsImportedCountedLoop", "goroutine is not in a bubble"},
		{"TestConstantFalse", ""},
		{"TestLocalCallback", "t.Parallel called inside synctest bubble"},
		{"TestImportedWait", "goroutine is not in a bubble"},
		{"TestImportedCallback", "t.Parallel called inside synctest bubble"},
		{"TestImportedPrefixSafe", ""},
		{"TestImportedLoopSafe", ""},
		{"TestImportedPrefix", "goroutine is not in a bubble"},
		{"TestPrecisionConvertFalse", ""},
		{"TestPrecisionConvertTrue", "goroutine is not in a bubble"},
		{"TestPrecisionRangeZero", ""},
		{"TestPrecisionRangeOne", "goroutine is not in a bubble"},
		{"TestPrecisionSwitchFalse", ""},
		{"TestPrecisionSwitchTrue", "goroutine is not in a bubble"},
		{"TestPrecisionSetup", "goroutine is not in a bubble"},
		{"TestPrecisionMultiAssign", "goroutine is not in a bubble"},
		{"TestPrecisionMultiZero", "goroutine is not in a bubble"},
		{"TestPrecisionReassignFalse", ""},
		{"TestPrecisionReassignTrue", "goroutine is not in a bubble"},
		{"TestPrecisionLocalZero", ""},
		{"TestPrecisionLocalConvertedFalse", ""},
		{"TestPrecisionLocalReassignFalse", ""},
		{"TestPrecisionLocalReassignTrue", "goroutine is not in a bubble"},
		{"TestPrecisionLocalForZero", ""},
		{"TestPrecisionLocalForOne", "goroutine is not in a bubble"},
		{"TestSemanticsIntDivideSafe", ""},
		{"TestSemanticsIntDivideUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsInt8Safe", ""},
		{"TestSemanticsInt8Unsafe", "goroutine is not in a bubble"},
		{"TestSemanticsUint8Safe", ""},
		{"TestSemanticsUint8Unsafe", "goroutine is not in a bubble"},
		{"TestSemanticsFloatCalcSafe", ""},
		{"TestSemanticsFloatCalcRoundedSafe", ""},
		{"TestSemanticsFloatTruncSafe", ""},
		{"TestSemanticsFloatTruncUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsComplexSafe", ""},
		{"TestSemanticsComplexUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsSnapshotSafe", ""},
		{"TestSemanticsSnapshotUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsSwapSafe", ""},
		{"TestSemanticsSwapUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsDeferredValueSafe", ""},
		{"TestSemanticsDeferredValueUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsDeferredClosureSafe", ""},
		{"TestSemanticsDeferredClosureUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsVariadicEmpty", ""},
		{"TestSemanticsVariadicZero", "goroutine is not in a bubble"},
		{"TestSemanticsVariadicOne", "goroutine is not in a bubble"},
		{"TestSemanticsSliceEmpty", ""},
		{"TestSemanticsSliceNil", ""},
		{"TestSemanticsSliceOne", "goroutine is not in a bubble"},
		{"TestSemanticsStringEmpty", ""},
		{"TestSemanticsStringRune", "goroutine is not in a bubble"},
		{"TestSemanticsMinMax", ""},
		{"TestSemanticsRealPartSafe", ""},
		{"TestSemanticsRealPartUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsLocalDeferValueSafe", ""},
		{"TestSemanticsLocalDeferValueUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsLocalDeferredClosureSafe", ""},
		{"TestSemanticsLocalSnapshotUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsLocalSwapSafe", ""},
		{"TestSemanticsLocalEmptySlice", ""},
		{"TestSemanticsLocalNilMap", ""},
		{"TestSemanticsNamedFunctionInside", ""},
		{"TestSemanticsNamedFunctionOutside", "goroutine is not in a bubble"},
		{"TestSemanticsCleanupOwnerMutation", "goroutine is not in a bubble"},
		{"TestSemanticsDeferredBranchSafe", ""},
		{"TestSemanticsDeferredBranchUnsafe", "goroutine is not in a bubble"},
		{"TestSemanticsReferenceCache", "goroutine is not in a bubble"},
		{"TestSemanticsUnevaluatedOperands", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command := []string{"go", "test", "-count=1", "-run", "^" + tc.name + "$"}
			if strings.HasPrefix(tc.name, "Benchmark") {
				command = []string{"go", "test", "-count=1", "-run", "^$", "-bench", "^" + tc.name + "$", "-benchtime=1x"}
			}
			if tc.name == "TestMain" {
				command = append([]string{"env", "BUBBLELINT_TEST_MAIN=1"}, command...)
			}
			command = append(command, ".")
			stdout, stderr, exit := runCommand(t, dir, command[0], command[1:]...)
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
	for _, name := range []string{"TestSemanticsHelperExitSkipsCleanup", "TestSemanticsCleanupExitSkipsOlder"} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, exit := runCommand(t, dir, "go", "test", "-count=1", "-run", "^"+name+"$", ".")
			checkAutofixExit(t, exit, 1, stdout, stderr)
			if !strings.Contains(stdout+stderr, "exit status 7") || strings.Contains(stdout+stderr, "goroutine is not in a bubble") {
				t.Fatalf("process exit did not prevent the older cleanup: %s%s", stdout, stderr)
			}
		})
	}
}
