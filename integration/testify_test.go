package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const testifySuiteSource = `package autofix
import (
 "testing"
 "testing/synctest"
 "github.com/stretchr/testify/suite"
)
type usedSuite struct { suite.Suite }
func TestRegistered(t *testing.T) {
 registered := new(usedSuite)
 suite.Run(t, registered)
}
func (s *usedSuite) SetupSuite() { synctest.Wait() } // want ST001
func (s *usedSuite) TestWait() { synctest.Wait() } // want ST001
func (s *usedSuite) Testlower() { synctest.Wait() } // want ST001
func (s *usedSuite) TestVariadic(values ...int) { synctest.Wait() } // want ST001
func (s *usedSuite) TestResult() int {
 synctest.Wait() // want ST001
 return 1
}
func (s *usedSuite) TestParallel() {
 synctest.Test(s.T(), func(t *testing.T) {
  t.Parallel() // want ST003
 })
}
func (s *usedSuite) TestSubtest() {
 s.Run("nested", func() { synctest.Wait() }) // want ST001
}
func (s *usedSuite) SetupSubTest() { synctest.Wait() } // want ST001
func (s *usedSuite) TearDownSubTest() { synctest.Wait() } // want ST001
func (s *usedSuite) TestOuterCleanup() {
 synctest.Test(s.T(), func(t *testing.T) {
  s.T().Cleanup(func() { synctest.Wait() }) // want ST001
 })
}
func (s *usedSuite) TestInnerCleanup() {
 synctest.Test(s.T(), func(t *testing.T) { t.Cleanup(synctest.Wait) })
}
func (s *usedSuite) TestHelper() { s.helper() }
func (s *usedSuite) helper() { synctest.Wait() } // want ST001
func TestSuiteRunInsideBubble(t *testing.T) {
 synctest.Test(t, func(t *testing.T) {
  suite.Run(t, new(usedSuite)) // want ST003
 })
}
type unusedSuite struct { suite.Suite }
func (s *unusedSuite) TestWait() { synctest.Wait() }
func unusedRegistration(t *testing.T) { suite.Run(t, new(unusedSuite)) }
type noTestsSuite struct { suite.Suite }
func (s *noTestsSuite) SetupSuite() { synctest.Wait() }
func TestNoTestMethods(t *testing.T) { suite.Run(t, new(noTestsSuite)) }
type wrongHookSuite struct { suite.Suite }
func (s *wrongHookSuite) SetupSuite(value int) { synctest.Wait() }
func (s *wrongHookSuite) HandleStats(name string, value int) { synctest.Wait() }
func (s *wrongHookSuite) TestSafe() {}
func TestWrongHook(t *testing.T) { suite.Run(t, new(wrongHookSuite)) }
type argumentSuite struct { suite.Suite }
func (s *argumentSuite) TestArgument(value int) { synctest.Wait() }
func TestArgumentInsideBubble(t *testing.T) {
 synctest.Test(t, func(t *testing.T) {
  suite.Run(t, new(argumentSuite)) // want ST003
 })
}
`

const testifyEmptySuiteSource = `package autofix
import (
 "testing"
 "testing/synctest"
 "github.com/stretchr/testify/suite"
)
type emptySuite struct { suite.Suite }
func (s *emptySuite) SetupSuite() { panic("empty suite setup must not run") }
func TestEmpty(t *testing.T) {
 synctest.Test(t, func(t *testing.T) { suite.Run(t, new(emptySuite)) })
}
`

const testifySuiteCleanupSource = `package autofix
import (
 "testing"
 "testing/synctest"
 "github.com/stretchr/testify/suite"
)
type cleanupSuite struct { suite.Suite }
func (s *cleanupSuite) SetupSuite() { s.T().Cleanup(synctest.Wait) } // want ST001
func (s *cleanupSuite) TearDownSuite() { s.T().Cleanup(synctest.Wait) } // want ST001
func (s *cleanupSuite) HandleStats(name string, stats *suite.SuiteInformation) {
 s.T().Cleanup(synctest.Wait) // want ST001
}
func (s *cleanupSuite) SetupTest() { s.T().Cleanup(synctest.Wait) }
func (s *cleanupSuite) TearDownTest() { s.T().Cleanup(synctest.Wait) }
func (s *cleanupSuite) TestSafe() {}
func TestCleanup(t *testing.T) {
 synctest.Test(t, func(_ *testing.T) { suite.Run(t, new(cleanupSuite)) })
}
`

const testifyMigrationSource = `package autofix
import (
 "testing"
 "time"
 "github.com/stretchr/testify/assert"
 "github.com/stretchr/testify/require"
)
func TestFunctionAssertion(t *testing.T) {
 done := make(chan struct{})
 go func() { time.Sleep(time.Millisecond); close(done) }()
 select {
 case <-done:
 case <-time.After(time.Second): // want ST101
  t.Fatal("worker did not finish")
 }
 require.True(t, true)
 require.NoError(t, nil)
}
func TestMethodAssertion(t *testing.T) {
 re := require.New(t)
 done := make(chan struct{})
 go func() { time.Sleep(time.Millisecond); close(done) }()
 select {
 case <-done:
 case <-time.After(time.Second): // want ST101
  t.Fatal("worker did not finish")
 }
 re.True(true)
}
func TestAssertPackage(t *testing.T) {
 done := make(chan struct{})
 go func() { time.Sleep(time.Millisecond); close(done) }()
 select {
 case <-done:
 case <-time.After(time.Second): // want ST101
  t.Fatal("worker did not finish")
 }
 assert.True(t, true, "answer %d", 42)
}
type customValue int
func (customValue) String() string { return time.Now().String() }
func TestCustomValue(t *testing.T) {
 done := make(chan struct{})
 go func() { time.Sleep(time.Millisecond); close(done) }()
 select {
 case <-done:
 case <-time.After(time.Second): t.Fatal("worker did not finish")
 }
 require.Equal(t, customValue(1), customValue(1))
}
func TestPollingAssertion(t *testing.T) {
 done := make(chan struct{})
 go func() { time.Sleep(time.Millisecond); close(done) }()
 select {
 case <-done:
 case <-time.After(time.Second): t.Fatal("worker did not finish")
 }
 require.Eventually(t, func() bool { return true }, time.Second, time.Millisecond)
}
`

const testifyMutableSuiteSource = `package autofix
import (
 "testing"
 "testing/synctest"
 "github.com/stretchr/testify/suite"
)
type mutableSuite struct { suite.Suite }
func TestMutableSuite(t *testing.T) { suite.Run(t, new(mutableSuite)) }
func (s *mutableSuite) TestCleanup() {
 synctest.Test(s.T(), func(t *testing.T) {
  s.SetT(t)
  s.T().Cleanup(synctest.Wait)
 })
}
`

const testifySuiteEntrySource = `package autofix
import (
 "sync"
 "testing"
 "time"
 "github.com/stretchr/testify/suite"
)
type entrySuite struct { suite.Suite }
func TestEntry(t *testing.T) { suite.Run(t, new(entrySuite)) }
func (s *entrySuite) TestWorker() { waitWorker(s.T()) }
type dormantSuite struct { suite.Suite }
func TestDormant(t *testing.T) { suite.Run(t, new(dormantSuite)) }
func (s *dormantSuite) TestEmpty() {}
func (s *dormantSuite) SetupSubTest() { waitWorker(s.T()); panic("unused subtest hook") }
func (s *dormantSuite) TearDownSubTest() { waitWorker(s.T()) }
type sharedSuite struct { suite.Suite }
func (s *sharedSuite) TestNested() { s.nested() }
func (s *sharedSuite) nested() { s.Run("nested", func() {}) }
type activeSuite struct { sharedSuite }
func TestActive(t *testing.T) { suite.Run(t, new(activeSuite)) }
func (s *activeSuite) SetupSubTest() { waitWorker(s.T()) }
func (s *activeSuite) TearDownSubTest() { waitWorker(s.T()) }
type quietSuite struct { sharedSuite }
func TestQuiet(t *testing.T) { suite.Run(t, new(quietSuite)) }
func waitWorker(t *testing.T) {
 var mutex sync.Mutex
 done := make(chan struct{})
 go func() { mutex.Lock(); mutex.Unlock(); close(done) }()
 select {
 case <-done:
 case <-time.After(time.Second): t.Fatal("worker did not finish")
 }
}
`

func writeTestifyModule(t *testing.T, source string) (string, string) {
	t.Helper()
	dir, path := writeAutofixModule(t, source)
	stdout, stderr, exit := runCommand(t, dir, "go", "mod", "edit", "-require=github.com/stretchr/testify@v1.10.0")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	stdout, stderr, exit = runCommand(t, dir, "go", "mod", "tidy")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	return dir, path
}

func checkTestifyDiagnostics(t *testing.T, sourcePath, stdout, stderr string) {
	t.Helper()
	data, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[string]string)
	for index, line := range strings.Split(string(data), "\n") {
		if _, code, ok := strings.Cut(line, "// want "); ok {
			want[strconv.Itoa(index+1)] = strings.TrimSpace(code)
		}
	}
	var result map[string]map[string][]struct{ Posn, Category string }
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("invalid analyzer output: %v\n%s%s", err, stdout, stderr)
	}
	for _, analyzers := range result {
		for _, diagnostic := range analyzers["bubblelint"] {
			position := strings.TrimPrefix(diagnostic.Posn, sourcePath+":")
			line, _, _ := strings.Cut(position, ":")
			if code, exists := want[line]; !exists || code != diagnostic.Category {
				t.Errorf("unexpected diagnostic: %+v", diagnostic)
			} else {
				delete(want, line)
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("missing diagnostics: %v\n%s%s", want, stdout, stderr)
	}
}

func TestTestifySuiteMisuse(t *testing.T) {
	if *cliBinary == "" {
		t.Skip("run make integration to test the standalone binary")
	}
	binary, err := filepath.Abs(*cliBinary)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source string
		run          bool
	}{
		{"misuse", testifySuiteSource, false},
		{"mutable-T", testifyMutableSuiteSource, true},
		{"empty", testifyEmptySuiteSource, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, path := writeTestifyModule(t, tc.source)
			stdout, stderr, exit := runCommand(t, dir, binary, "-json", "./...")
			checkAutofixExit(t, exit, 0, stdout, stderr)
			checkTestifyDiagnostics(t, path, stdout, stderr)
			if tc.run {
				stdout, stderr, exit = runCommand(t, dir, "go", "test", "-race", "-count=1", "./...")
				checkAutofixExit(t, exit, 0, stdout, stderr)
			}
		})
	}
}

func TestTestifySuiteCleanupOwnership(t *testing.T) {
	if *cliBinary == "" {
		t.Skip("run make integration to test the standalone binary")
	}
	binary, err := filepath.Abs(*cliBinary)
	if err != nil {
		t.Fatal(err)
	}
	dir, path := writeTestifyModule(t, testifySuiteCleanupSource)
	stdout, stderr, exit := runCommand(t, dir, binary, "-json", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	checkTestifyDiagnostics(t, path, stdout, stderr)
	stdout, stderr, exit = runCommand(t, dir, "go", "test", "-count=1", "-v", "./...")
	if exit != 1 || !strings.Contains(stdout+stderr, "goroutine is not in a bubble") ||
		!strings.Contains(stdout+stderr, "--- PASS: TestCleanup/TestSafe") {
		t.Fatalf("expected parent cleanup to fail after a passing suite test, got exit %d\n%s%s", exit, stdout, stderr)
	}
}

func TestTestifyMigrationFix(t *testing.T) {
	if *cliBinary == "" {
		t.Skip("run make integration to test the standalone binary")
	}
	binary, err := filepath.Abs(*cliBinary)
	if err != nil {
		t.Fatal(err)
	}
	dir, path := writeTestifyModule(t, testifyMigrationSource)
	stdout, stderr, exit := runCommand(t, dir, binary, "-checks=ST101", "-json", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	checkTestifyDiagnostics(t, path, stdout, stderr)
	stdout, stderr, exit = runCommand(t, dir, "go", "test", "-race", "-count=1", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	stdout, stderr, exit = runCommand(t, dir, binary, "-checks=ST101", "-fix", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	stdout, stderr, exit = runCommand(t, dir, "go", "test", "-race", "-count=1", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	stdout, stderr, exit = runCommand(t, dir, binary, "-checks=ST101", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
}

func TestTestifySuiteMigrationEntries(t *testing.T) {
	if *cliBinary == "" {
		t.Skip("run make integration to test the standalone binary")
	}
	binary, err := filepath.Abs(*cliBinary)
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := writeTestifyModule(t, testifySuiteEntrySource)
	stdout, stderr, exit := runCommand(t, dir, binary, "-checks=all", "-explain-migration", "-json", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
	var result map[string]map[string][]struct {
		Category string
		Related  []struct{ Message string }
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, analyzers := range result {
		for _, diagnostic := range analyzers["bubblelint"] {
			count++
			if diagnostic.Category != "migration" {
				t.Fatalf("unexpected migration recommendation: %+v", diagnostic)
			}
			var entries []string
			for _, related := range diagnostic.Related {
				if name, ok := strings.CutPrefix(related.Message, "test entry: "); ok {
					entries = append(entries, name)
				}
			}
			slices.Sort(entries)
			if !slices.Equal(entries, []string{"TestActive", "TestEntry"}) {
				t.Fatalf("suite helper has incorrect test entries %v: %+v", entries, diagnostic)
			}
		}
	}
	if count != 1 {
		t.Fatalf("got %d diagnostics, want one withheld migration\n%s%s", count, stdout, stderr)
	}
	stdout, stderr, exit = runCommand(t, dir, "go", "test", "-race", "-count=1", "./...")
	checkAutofixExit(t, exit, 0, stdout, stderr)
}
