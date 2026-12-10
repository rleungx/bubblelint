package bubblelint

import (
	"go/ast"
	"go/types"
)

// Function outcomes distinguish returning, stack unwinding, process exit and
// incomplete analysis. A missing summary is never proof that a call cannot return.
type callExit uint8

const (
	returnsNormally callExit = 1 << iota
	panics
	goexits
	exitsProcess
	exitUnknown
	blocksForever
)

func (exit callExit) continues() bool { return exit&(returnsNormally|exitUnknown) != 0 }

func (exit callExit) unwinds() bool { return exit&(panics|goexits) != 0 }

func (c *checker) callExit(call *ast.CallExpr) callExit {
	if id, ok := c.resolve(call.Fun).(*ast.Ident); ok {
		if builtin, ok := c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "panic" {
			return panics
		}
	}
	return functionExit(c.object(call.Fun))
}

func functionExit(fn *types.Func) callExit {
	if fn == nil || fn.Pkg() == nil {
		return 0
	}
	switch fn.Pkg().Path() {
	case "runtime":
		if fn.Name() == "Goexit" {
			return goexits
		}
	case "os":
		if fn.Name() == "Exit" {
			return exitsProcess
		}
	case "log":
		if fn.Name() == "Fatal" || fn.Name() == "Fatalf" || fn.Name() == "Fatalln" {
			return exitsProcess
		}
	case "testing":
		switch fn.Name() {
		case "Fatal", "Fatalf", "FailNow", "Skip", "Skipf", "SkipNow":
			return goexits
		}
	}
	return 0
}

func deferredExit(parent, child callExit, recovered bool) callExit {
	result := child &^ (returnsNormally | exitUnknown)
	if child.continues() {
		if recovered && parent&panics != 0 {
			parent = parent&^panics | returnsNormally
		}
		result |= parent
	}
	return result
}
