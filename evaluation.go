package bubblelint

import (
	"go/ast"
	"go/types"
)

// Constants have no runtime child evaluations. unsafe's size/offset intrinsics
// also leave their operands unevaluated for type parameters, whose sizes need
// not be constants. Keep this execution rule shared with fact construction.
func (c *checker) unevaluated(expr ast.Expr) bool {
	if c.pass.TypesInfo.Types[expr].Value != nil {
		return true
	}
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok {
		return false
	}
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	object, ok := c.pass.TypesInfo.ObjectOf(selector.Sel).(*types.Builtin)
	if !ok || object.Pkg() == nil || object.Pkg().Path() != "unsafe" {
		return false
	}
	switch object.Name() {
	case "Sizeof", "Alignof", "Offsetof":
		return true
	}
	return false
}
