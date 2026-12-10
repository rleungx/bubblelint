package bubbleresources

import (
	"resourcehelper"
	"testing"
	"testing/synctest"
	"time"
)

func TestCloseOutside(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	close(ch) // want "ST004:"
}

func TestSendOutside(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
	ch <- 1 // want "ST004:"
}

func TestReceiveOutside(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1); ch <- 1 })
	<-ch // want "ST004:"
}

func TestSelectOutside(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int) })
	select {
	case <-ch: // want "ST004:"
	default:
	}
}

func TestRangeOutside(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int); close(ch) })
	for range ch { // want "ST004:"
	}
}

func TestSiblingBubbles(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
	synctest.Test(t, func(*testing.T) {
		ch <- 1 // want "ST004:"
	})
}

func TestTimerStop(t *testing.T) {
	var timer *time.Timer
	synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
	timer.Stop() // want "ST004:"
}

func TestTimerReset(t *testing.T) {
	var timer *time.Timer
	synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
	timer.Reset(time.Hour) // want "ST004:"
}

func TestTickerStop(t *testing.T) {
	var ticker *time.Ticker
	synctest.Test(t, func(*testing.T) { ticker = time.NewTicker(time.Hour) })
	ticker.Stop() // want "ST004:"
}

func TestTickerReset(t *testing.T) {
	var ticker *time.Ticker
	synctest.Test(t, func(*testing.T) { ticker = time.NewTicker(time.Hour) })
	ticker.Reset(time.Hour) // want "ST004:"
}

func TestAfterChannel(t *testing.T) {
	var ch <-chan time.Time
	synctest.Test(t, func(*testing.T) { ch = time.After(time.Hour) })
	<-ch // want "ST004:"
}

func TestTickChannel(t *testing.T) {
	var ch <-chan time.Time
	synctest.Test(t, func(*testing.T) { ch = time.Tick(time.Hour) })
	<-ch // want "ST004:"
}

func TestFreshTimerChannel(t *testing.T) {
	var ch <-chan time.Time
	synctest.Test(t, func(*testing.T) { ch = time.NewTimer(time.Hour).C })
	<-ch // want "ST004:"
}

func TestConvertedAlias(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
	alias := (<-chan int)(ch)
	<-alias // want "ST004:"
}

func closeLocal(ch chan struct{}) { close(ch) } // want "ST004:"
func TestLocalHelper(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	closeLocal(ch)
}

func TestImportedHelper(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	resourcehelper.Close(ch) // want "ST004:"
}

func TestImportedSend(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
	resourcehelper.Send(ch) // want "ST004:"
}

func TestImportedReceive(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1); ch <- 1 })
	resourcehelper.Receive(ch) // want "ST004:"
}

func TestImportedRange(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int); close(ch) })
	resourcehelper.Drain(ch) // want "ST004:"
}

func TestImportedDefer(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	resourcehelper.DeferClose(ch) // want "ST004:"
}

func TestImportedSiblingBubbles(t *testing.T) {
	var ch chan struct{}
	resourcehelper.Run(t, func(*testing.T) { ch = make(chan struct{}) })
	resourcehelper.Run(t, func(*testing.T) {
		close(ch) // want "ST004:"
	})
}

func TestImportedRunner(t *testing.T) {
	var ch chan struct{}
	resourcehelper.Run(t, func(*testing.T) { ch = make(chan struct{}) })
	close(ch) // want "ST004:"
}

func TestImportedProtocol(t *testing.T) {
	resourcehelper.CrossClose(t) // want "ST004:"
}

func TestImportedTimer(t *testing.T) {
	resourcehelper.CrossTimer(t) // want "ST004:"
}

func TestDeferredClose(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	defer close(ch) // want "ST004:"
}

func TestOuterCleanup(t *testing.T) {
	synctest.Test(t, func(*testing.T) {
		ch := make(chan struct{})
		t.Cleanup(func() { close(ch) }) // want "ST004:"
	})
}

func TestTimerMethodValue(t *testing.T) {
	var stop func() bool
	synctest.Test(t, func(*testing.T) {
		timer := time.NewTimer(time.Hour)
		stop = timer.Stop
	})
	stop() // want "ST004:"
}

func TestTimerMethodExpression(t *testing.T) {
	var timer *time.Timer
	synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
	(*time.Timer).Stop(timer) // want "ST004:"
}

func TestAfterFuncStop(t *testing.T) {
	var timer *time.Timer
	synctest.Test(t, func(*testing.T) {
		timer = time.AfterFunc(time.Hour, func() {})
		timer.Stop()
	})
	timer.Stop() // want "ST004:"
}

func TestSafe(t *testing.T) {
	outside := make(chan int, 1)
	outside <- 1
	synctest.Test(t, func(bt *testing.T) {
		<-outside
		ch := make(chan struct{})
		alias := ch
		bt.Cleanup(func() { close(alias) })
		timer := time.NewTimer(time.Hour)
		timer.Reset(time.Minute)
		resourcehelper.Stop(timer)
		ticker := time.NewTicker(time.Second)
		ticker.Reset(time.Minute)
		ticker.Stop()
	})
}

func TestSafeReassignment(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	ch = make(chan struct{})
	close(ch)
}

func TestSafeHeaderOperations(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
	_, _ = len(ch), cap(ch)
}

func TestSafeTimerChannelReplacement(t *testing.T) {
	var timer *time.Timer
	synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
	channel := make(chan time.Time)
	close(channel)
	timer.C = channel
	<-timer.C
}

func TestSafeNilTick(t *testing.T) {
	var ch <-chan time.Time
	synctest.Test(t, func(*testing.T) { ch = time.Tick(0) })
	select {
	case <-ch:
	default:
	}
}

func TestSafeImmutableWorker(t *testing.T) {
	synctest.Test(t, func(*testing.T) {
		ch := make(chan struct{})
		go func() { close(ch) }()
		<-ch
	})
}

func TestSafeOutsideTimer(t *testing.T) {
	timer := time.NewTimer(time.Hour)
	synctest.Test(t, func(*testing.T) { timer.Stop() })
}

func TestSafeHelperInSiblingBubbles(t *testing.T) {
	synctest.Test(t, func(*testing.T) { resourcehelper.Close(make(chan struct{})) })
	synctest.Test(t, func(*testing.T) { resourcehelper.Close(make(chan struct{})) })
}

func replaceChannel(ch *chan struct{}) { *ch = make(chan struct{}) }
func TestSafeAddressEscape(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	replaceChannel(&ch)
	close(ch)
}

func TestSafeAfterFuncChannel(t *testing.T) {
	var ch <-chan time.Time
	synctest.Test(t, func(*testing.T) { ch = time.AfterFunc(time.Hour, func() {}).C })
	select {
	case <-ch:
	default:
	}
	resourcehelper.AfterFuncChannel(t)
}

func TestSafeRangeReassignment(t *testing.T) {
	ch := make(chan int, 2)
	ch <- 1
	ch <- 2
	close(ch)
	for range ch {
		synctest.Test(t, func(*testing.T) { ch = make(chan int) })
	}
	resourcehelper.RangeReassignment(t)
}

func TestAmbiguousSendArgument(t *testing.T) {
	ch := make(chan int, 1)
	ch <- func() int {
		synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
		return 1
	}()
}

func TestAmbiguousTimerArgument(t *testing.T) {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	timer.Reset(func() time.Duration {
		synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
		return time.Hour
	}())
}

func TestAmbiguousDeferredTimerArgument(t *testing.T) {
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	defer (*time.Timer).Reset(timer, func() time.Duration {
		synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
		return time.Hour
	}())
}

func TestAmbiguousSendArgumentReverse(t *testing.T) {
	var ch chan int
	synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
	ch <- func() int { ch = make(chan int, 1); return 1 }()
}

func TestAmbiguousTimerArgumentReverse(t *testing.T) {
	var timer *time.Timer
	synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
	timer.Reset(func() time.Duration {
		timer = time.NewTimer(time.Hour)
		return time.Hour
	}())
}

func TestAmbiguousImportedArguments(t *testing.T) {
	resourcehelper.TimerArgument(t)
	resourcehelper.SendArgument(t)
}
