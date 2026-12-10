package callvalues

import (
	"callvalues/helper"
	"testing"
	"testing/synctest"
	"time"
)

func TestSemanticsCaptureWriteSafe(t *testing.T) {
	flag := true
	set := func() { flag = false }
	set()
	if flag {
		synctest.Wait()
	}
}

func TestSemanticsCaptureWriteUnsafe(t *testing.T) {
	flag := false
	set := func() { flag = true }
	set()
	if flag {
		synctest.Wait() // want "ST001:"
	}
}

func TestSemanticsImportedCaptureWriteSafe(t *testing.T) { helper.SemanticsCaptureWrite(false) }

func TestSemanticsImportedCaptureWriteUnsafe(t *testing.T) {
	helper.SemanticsCaptureWrite(true) // want "ST001:"
}

func TestSemanticsCaptureCachedToggle(t *testing.T) {
	flag := true
	flip := func() { flag = !flag }
	helper.Call(flip)
	if flag {
		synctest.Wait()
	}
	helper.Call(flip)
	if !flag {
		synctest.Wait()
	}
	helper.Call(flip)
	if flag {
		synctest.Wait()
	}
	if !flag {
		synctest.Wait() // want "ST001:"
	}
}

func TestSemanticsCaptureSiblingBranches(t *testing.T) {
	flag := true
	clear := func() { flag = false }
	if time.Now().Unix() > 0 {
		clear()
	} else {
		flag = false
	}
	if flag {
		synctest.Wait()
	}
}

func TestSemanticsCaptureDeferredWriteSafe(t *testing.T) {
	flag := true
	defer func() {
		if flag {
			synctest.Wait()
		}
	}()
	defer func() { flag = false }()
}

func TestSemanticsConcurrentWriteUnsafe(t *testing.T) {
	flag := false
	done := make(chan struct{})
	go func() { flag = true; close(done) }()
	<-done
	if flag {
		synctest.Wait() /* want "ST001:" */
	}
}
