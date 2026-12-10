package reflectedtests

import (
	"reflectedhelper"
	"testframework"
	"testing"
	"testing/synctest"
	"time"
)

type suite struct{ testframework.Base }

func TestSuite(t *testing.T) {
	run := testframework.Run
	registered := &suite{}
	run(t, registered)
}
func (*suite) TestWait(t *testing.T) { synctest.Wait() } // want "ST001:"
func (*suite) TestNested(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {}) // want "ST002:"
	})
}
func (*suite) TestParallel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { t.Parallel() }) // want "ST003:"
}
func (*suite) TestCleanup(t *testing.T) {
	synctest.Test(t, func(inner *testing.T) {
		t.Cleanup(synctest.Wait) // want "ST001:"
		inner.Cleanup(synctest.Wait)
	})
}
func (*suite) TestSafe(t *testing.T) {
	t.Run("child", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) { synctest.Wait() })
	})
}
func (*suite) TestMigration(t *testing.T) {
	done := make(chan struct{})
	go func() { time.Sleep(time.Millisecond); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("worker did not finish")
	}
}

type unused struct{ testframework.Base }

func (unused) TestWait(t *testing.T) { synctest.Wait() }
func unreachable(t *testing.T)       { testframework.Run(t, unused{}) }

type hooks struct{ testframework.Base }

func (hooks) Setup(t *testing.T)    { synctest.Wait() } // want "ST001:"
func (hooks) Teardown(t *testing.T) { synctest.Wait() } // want "ST001:"
func (hooks) TestSafe(t *testing.T) {}
func TestHooks(t *testing.T)        { testframework.Run(t, hooks{}) }

type fatalSetup struct{ testframework.Base }

func (fatalSetup) Setup(t *testing.T)           { t.Fatal("setup failed") }
func (fatalSetup) TestUnreachable(t *testing.T) { synctest.Wait() }
func (fatalSetup) Teardown(t *testing.T)        { t.Cleanup(synctest.Wait) } // want "ST001:"
func TestFatalSetup(t *testing.T)               { testframework.Run(t, fatalSetup{}) }

type empty struct{ testframework.Base }

func (empty) Setup(t *testing.T) { synctest.Wait() }
func TestEmpty(t *testing.T)     { synctest.Test(t, func(t *testing.T) { testframework.Run(t, empty{}) }) }

type invalid struct{ testframework.Base }

func (invalid) TestWrong(t *testing.T, n int) { synctest.Wait() }
func (invalid) TestZUnreachable(t *testing.T) { synctest.Wait() }
func TestInvalid(t *testing.T)                { testframework.Run(t, invalid{}) }
func TestRunnerInBubble(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		testframework.Run(t, &suite{}) // want "ST003:"
	})
}

type promoted struct{ reflectedhelper.Suite }

func TestImportedMethod(t *testing.T) { testframework.Run(t, promoted{}) } // want "ST001:"

func TestUnresolved(t *testing.T) {
	var value testframework.Suite
	if time.Now().Unix()%2 == 0 {
		value = unused{}
	} else {
		value = empty{}
	}
	testframework.Run(t, value)
}
