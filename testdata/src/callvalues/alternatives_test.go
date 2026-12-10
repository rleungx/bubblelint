package callvalues

import (
	"callvalues/helper"
	"testing"
	"testing/synctest"
)

func semanticsChoose(flag bool, assign func(func())) {
	if flag {
		assign(synctest.Wait)
	} else {
		assign(func() {})
	}
}

func semanticsChooseSafe(flag bool, assign func(func())) {
	if flag {
		assign(func() {})
	} else {
		assign(func() {})
	}
}

func semanticsReplace(flag bool, assign func(func())) {
	if flag {
		assign(func() {})
	}
}

func TestSemanticsChoiceUnsafe(t *testing.T) {
	callback := func() {}
	semanticsChoose(t.Name() != "", func(f func()) { callback = f })
	callback() // want "ST001:"
}

func TestSemanticsChoiceSafe(t *testing.T) {
	callback := func() {}
	semanticsChooseSafe(t.Name() != "", func(f func()) { callback = f })
	callback()
}

func TestSemanticsRetainedChoiceUnsafe(t *testing.T) {
	callback := synctest.Wait
	semanticsReplace(t.Name() == "", func(f func()) { callback = f })
	callback() // want "ST001:"
}

func TestSemanticsRetainedChoiceSafe(t *testing.T) {
	callback := func() {}
	semanticsReplace(t.Name() == "", func(f func()) { callback = f })
	callback()
}

func TestSemanticsImportedChoiceUnsafe(t *testing.T) {
	callback := func() {}
	helper.SemanticsChoose(t.Name() != "", func(f func()) { callback = f })
	callback() // want "ST001:"
}

func TestSemanticsImportedChoiceSafe(t *testing.T) {
	callback := func() {}
	helper.SemanticsChooseSafe(t.Name() != "", func(f func()) { callback = f })
	callback()
}

func TestSemanticsDeferredChoiceUnsafe(t *testing.T) {
	callback := func() {}
	semanticsChoose(t.Name() != "", func(f func()) { callback = f })
	defer callback() // want "ST001:"
}

func TestSemanticsCleanupChoiceUnsafe(t *testing.T) {
	callback := func() {}
	semanticsChoose(t.Name() != "", func(f func()) { callback = f })
	t.Cleanup(
		callback, // want "ST001:"
	)
}

func TestSemanticsOwnerChoiceUnsafe(t *testing.T) {
	synctest.Test(t, func(bt *testing.T) {
		target := t
		assign := func(flag bool) {
			if flag {
				target = bt
			} else {
				target = t
			}
		}
		assign(bt.Name() != "")
		target.Parallel() // want "ST003:"
	})
}

func TestSemanticsOwnerChoiceSafe(t *testing.T) {
	t.Run("ordinary", func(child *testing.T) {
		target := t
		assign := func(flag bool) {
			if flag {
				target = child
			} else {
				target = t
			}
		}
		assign(child.Name() != "")
		target.Deadline()
	})
}
