package bubblelint

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"sort"
	"strings"
)

// Arguments retain only immutable booleans, known callbacks and T ownership.
// Unknown values never acquire the identity of a previous invocation.
type argumentValue struct {
	boolean byte // 0: unknown, 1: false, 2: true
	test    *testContext
	local   *boundCallback
	remote  *misuseClosure
}

type boundCallback struct {
	expr   ast.Expr
	tests  map[types.Object]testContext
	values map[types.Object]argumentValue
	key    string
	depth  int
}

const maxCallbackDepth = 8

func (c *checker) boundArgument(expr ast.Expr, s state) (argumentValue, bool) {
	id, ok := c.resolveValue(expr).(*ast.Ident)
	if !ok {
		return argumentValue{}, false
	}
	value, known := s.values[c.pass.TypesInfo.ObjectOf(id)]
	return value, known
}

func (c *checker) booleanValue(expr ast.Expr, s state) byte {
	expr = c.resolveValue(expr)
	if value := c.pass.TypesInfo.Types[expr].Value; value != nil && value.Kind() == constant.Bool {
		if constant.BoolVal(value) {
			return 2
		}
		return 1
	}
	if value, known := c.boundArgument(expr, s); known {
		return value.boolean
	}
	switch expr := expr.(type) {
	case *ast.UnaryExpr:
		if expr.Op == token.NOT {
			return invertBoolean(c.booleanValue(expr.X, s))
		}
	case *ast.BinaryExpr:
		return combineBooleans(expr.Op, c.booleanValue(expr.X, s), c.booleanValue(expr.Y, s))
	}
	return 0
}

// Package variables can be changed by another package. Their initializer is
// not an immutable argument value, even if this package contains no writes.
func (c *checker) resolveValue(expr ast.Expr) ast.Expr {
	seen := make(map[types.Object]bool)
	for {
		expr = ast.Unparen(expr)
		id, ok := expr.(*ast.Ident)
		if !ok {
			return expr
		}
		obj := c.pass.TypesInfo.ObjectOf(id)
		if variable, ok := obj.(*types.Var); ok && variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope() {
			return expr
		}
		if seen[obj] || c.aliases[obj] == nil {
			return expr
		}
		seen[obj], expr = true, c.aliases[obj]
	}
}

func invertBoolean(value byte) byte {
	if value != 0 {
		return 3 - value
	}
	return 0
}

func combineBooleans(op token.Token, left, right byte) byte {
	switch op {
	case token.LAND:
		if left == 1 || right == 1 {
			return 1
		}
		if left == 2 {
			return right
		}
	case token.LOR:
		if left == 2 || right == 2 {
			return 2
		}
		if left == 1 {
			return right
		}
	case token.EQL, token.NEQ:
		if left != 0 && right != 0 {
			if (left == right) == (op == token.EQL) {
				return 2
			}
			return 1
		}
	}
	return 0
}

func (c *checker) argument(expr ast.Expr, s state) argumentValue {
	if value, known := c.boundArgument(expr, s); known {
		return value
	}
	if context, known := c.testContext(expr, s); known {
		return argumentValue{test: &context}
	}
	if boolean := c.booleanValue(expr, s); boolean != 0 {
		return argumentValue{boolean: boolean}
	}
	expr = c.resolve(expr)
	if _, literal := expr.(*ast.FuncLit); !literal && c.object(expr) == nil {
		return argumentValue{}
	}
	position := expr.Pos()
	if fn, known := c.callable(expr); known {
		position = fn.body.Pos()
	}
	tests, values := capturedArguments(s, position)
	depth := 1
	for _, value := range values {
		if value.local != nil {
			depth = max(depth, value.local.depth+1)
		}
		if value.remote != nil {
			depth = max(depth, value.remote.depth+1)
		}
	}
	// Recursive helpers can manufacture an unbounded chain of new closures.
	// Passing an existing callback through wrappers does not increase depth.
	if depth > maxCallbackDepth {
		return argumentValue{}
	}
	key := fmt.Sprintf("%d[%s]", expr.Pos(), argumentBindingsKey(tests, values))
	return argumentValue{local: &boundCallback{expr, tests, values, key, depth}}
}

func (c *checker) arguments(args []ast.Expr, s state) []argumentValue {
	values := make([]argumentValue, len(args))
	for i, arg := range args {
		values[i] = c.argument(arg, s)
	}
	return values
}

func capturedArguments(s state, position token.Pos) (map[types.Object]testContext, map[types.Object]argumentValue) {
	tests := make(map[types.Object]testContext)
	values := make(map[types.Object]argumentValue)
	for obj, context := range s.tests {
		if scope := obj.Parent(); scope != nil && scope.Contains(position) {
			tests[obj] = context
		}
	}
	for obj, value := range s.values {
		if scope := obj.Parent(); scope != nil && scope.Contains(position) {
			values[obj] = value
		}
	}
	return tests, values
}

func argumentBindingsKey(tests map[types.Object]testContext, values map[types.Object]argumentValue) string {
	var keys []string
	for obj, context := range tests {
		keys = append(keys, fmt.Sprintf("%d:t%t/%t/%s", obj.Pos(), context.bubble, context.synctest, suiteTypeKey(context.suite)))
	}
	for obj, value := range values {
		keys = append(keys, fmt.Sprintf("%d:%s", obj.Pos(), value.key()))
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func suiteTypeKey(typ types.Type) string {
	if typ == nil {
		return ""
	}
	return types.TypeString(typ, func(pkg *types.Package) string { return pkg.Path() })
}

func (v argumentValue) key() string {
	switch {
	case v.local != nil:
		return "f" + v.local.key
	case v.remote != nil:
		return "r" + v.remote.key
	case v.test != nil:
		return fmt.Sprintf("t%t/%t/%s", v.test.bubble, v.test.synctest, suiteTypeKey(v.test.suite))
	default:
		return fmt.Sprintf("b%d", v.boolean)
	}
}

func (c *checker) invokeArgument(value argumentValue, s state, args []argumentValue, callbackT *testContext, site ast.Node) bool {
	if value.remote != nil {
		return c.invokeMisuse(value.remote, s, args, callbackT, site)
	}
	if value.local == nil {
		return s.async
	}
	bound := value.local
	s.tests, s.values = maps.Clone(bound.tests), maps.Clone(bound.values)
	if fn, known := c.callable(bound.expr); known {
		if target, receiver := c.misuseTarget(bound.expr); target != nil {
			var context *testContext
			if target.Expression && len(args) != 0 {
				context, args = args[0].test, args[1:]
			} else if receiver != nil {
				context = c.argument(receiver, s).test
			}
			if method := c.object(bound.expr); context != nil && method.Type().(*types.Signature).Recv() != nil {
				obj := method.Origin().Type().(*types.Signature).Recv()
				if !c.assigned[obj] {
					s.tests[obj] = *context
				}
			}
		}
		return c.invokeValues(fn, s, args, callbackT)
	}
	target, receiver := c.misuseTarget(bound.expr)
	if target == nil {
		return s.async
	}
	closure := &misuseClosure{target: target}
	if receiver != nil {
		closure.receiver = c.argument(receiver, s)
	}
	return c.invokeMisuse(closure, s, args, callbackT, bound.expr)
}
