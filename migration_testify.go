package bubblelint

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

func testifyAssertionPackage(fn *types.Func) bool {
	return fn != nil && fn.Pkg() != nil && (fn.Pkg().Path() == "github.com/stretchr/testify/assert" ||
		fn.Pkg().Path() == "github.com/stretchr/testify/require")
}

// Primitive operands cannot invoke user-defined Error, String, or comparison
// callbacks while formatting a failure. Keep known external effects blocked.
func (m *migration) testifyAssertion(call *ast.CallExpr) bool {
	fn := m.c.object(call.Fun)
	if !testifyAssertionPackage(fn) {
		return false
	}
	var required int
	switch strings.TrimSuffix(fn.Name(), "f") {
	case "True", "False", "Nil", "NotNil", "NoError", "Zero", "NotZero", "Empty", "NotEmpty":
		required = 1
	case "Equal", "NotEqual", "Exactly", "Len":
		required = 2
	default:
		return false
	}
	args := call.Args
	if fn.Type().(*types.Signature).Recv() == nil {
		if len(args) == 0 || !m.testArgument(args[0]) {
			return false
		}
		args = args[1:]
	} else {
		_, receiver, methodArgs := m.c.methodCall(call)
		id, ok := ast.Unparen(receiver).(*ast.Ident)
		if !ok || !m.assertions[m.c.pass.TypesInfo.ObjectOf(id)] {
			return false
		}
		args = methodArgs
	}
	if len(args) < required {
		return false
	}
	for _, arg := range args {
		if !m.scalar(arg) && !m.c.pass.TypesInfo.Types[arg].IsNil() {
			return false
		}
	}
	return m.testifyEffects(fn)
}

func (m *migration) testArgument(expr ast.Expr) bool {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	return ok && isTestingT(m.c.pass.TypesInfo.TypeOf(id)) && m.tests[m.c.pass.TypesInfo.ObjectOf(id)]
}

func (m *migration) assignTestifyAssertions(assign *ast.AssignStmt) bool {
	if assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return false
	}
	id, ok := assign.Lhs[0].(*ast.Ident)
	if !ok || m.c.assignments[m.c.pass.TypesInfo.ObjectOf(id)] != 1 {
		return false
	}
	call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
	if !ok {
		return false
	}
	fn := m.c.object(call.Fun)
	if !testifyAssertionPackage(fn) || fn.Name() != "New" || fn.Type().(*types.Signature).Recv() != nil ||
		len(call.Args) != 1 || !m.testArgument(call.Args[0]) || !m.testifyEffects(fn) {
		return false
	}
	m.assertions[m.c.pass.TypesInfo.ObjectOf(id)] = true
	return true
}

func (m *migration) testifyEffects(fn *types.Func) bool {
	if m.c.effects == nil {
		return false
	}
	fact := m.c.importMigrationFact(fn)
	if fact == nil {
		return false
	}
	for _, reason := range fact.Reasons {
		if reason.Kind.blocked() || reason.Kind == effectMutex || reason.Kind == effectClock || reason.Kind == effectPolling {
			return false
		}
	}
	return true
}
