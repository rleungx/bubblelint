package resourcehelper

import (
	"testing"
	"testing/synctest"
	"time"
)

func Close(ch chan struct{})               { close(ch) }
func Send(ch chan int)                     { ch <- 1 }
func Receive(ch chan int)                  { <-ch }
func Stop(timer *time.Timer)               { timer.Stop() }
func Run(t *testing.T, f func(*testing.T)) { synctest.Test(t, f) }
func CrossClose(t *testing.T) {
	var ch chan struct{}
	synctest.Test(t, func(*testing.T) { ch = make(chan struct{}) })
	close(ch)
}
func CrossTimer(t *testing.T) {
	var timer *time.Timer
	synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
	timer.Stop()
}
func DeferClose(ch chan struct{}) { defer close(ch) }

func Drain(ch chan int) {
	for range ch {
	}
}

func AfterFuncChannel(t *testing.T) {
	var ch <-chan time.Time
	synctest.Test(t, func(*testing.T) { ch = time.AfterFunc(time.Hour, func() {}).C })
	select {
	case <-ch:
	default:
	}
}

func RangeReassignment(t *testing.T) {
	ch := make(chan int, 2)
	ch <- 1
	ch <- 2
	close(ch)
	for range ch {
		synctest.Test(t, func(*testing.T) { ch = make(chan int) })
	}
}

func TimerArgument(t *testing.T) {
	timer := time.NewTimer(time.Hour)
	timer.Reset(func() time.Duration {
		synctest.Test(t, func(*testing.T) { timer = time.NewTimer(time.Hour) })
		return time.Hour
	}())
}

func SendArgument(t *testing.T) {
	ch := make(chan int, 1)
	ch <- func() int {
		synctest.Test(t, func(*testing.T) { ch = make(chan int, 1) })
		return 1
	}()
}
