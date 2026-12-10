package bubblelint

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"sort"
	"strconv"
)

// Arguments retain bounded scalars, known callbacks and T ownership.
// Unknown values never acquire the identity of a previous invocation.
type argumentValue struct {
	alternatives *argumentAlternatives
	scalar       scalar
	collection   *collection
	source       ast.Expr // diagnostic provenance of this value use
	callback     bool     // preserve the originating reference when forwarded through parameters
	resource     *bubbleResource
	test         *testContext
	local        *boundCallback
	remote       *misuseClosure
}

type boundCallback struct {
	expr     ast.Expr
	tests    map[types.Object]testContext
	values   map[types.Object]argumentValue
	refs     map[types.Object]valueReference[types.Object]
	key      string
	depth    int
	typeArgs []scalarType
}

const maxCallbackDepth = 8

func (c *checker) boundArgument(expr ast.Expr, s state) (argumentValue, bool) {
	if id, ok := ast.Unparen(expr).(*ast.Ident); ok {
		obj := c.pass.TypesInfo.ObjectOf(id)
		if reference, known := s.references[obj]; known && s.store != nil {
			return reference.read(s.store), true
		}
		if value, known := s.values[obj]; known {
			return value, true
		}
	}
	id, ok := c.resolveValue(expr).(*ast.Ident)
	if !ok {
		return argumentValue{}, false
	}
	value, known := s.values[c.pass.TypesInfo.ObjectOf(id)]
	return value, known
}

func (c *checker) booleanValue(expr ast.Expr, s state) byte {
	return c.scalarValue(expr, s).truth()
}

// Scalar lookup is pure: callers walk expression effects separately. This same
// domain is used by serialized helper expressions and CFG branch predicates.
func (c *checker) scalarValue(expr ast.Expr, s state) scalar {
	if value, known := c.boundArgument(expr, s); known {
		return value.scalar
	}
	expr = c.resolveValue(expr)
	typ := c.scalarType(c.pass.TypesInfo.TypeOf(expr), s)
	if value := c.pass.TypesInfo.Types[expr].Value; value != nil {
		return typ.apply(scalarOf(value))
	}
	switch expr := expr.(type) {
	case *ast.Ident:
		obj := c.pass.TypesInfo.ObjectOf(expr)
		if c.trackValue(obj) && c.assignments[obj] == 1 {
			if value, known := c.zeroValues[obj]; known {
				return value
			}
		}
	case *ast.BasicLit:
		return typ.apply(scalarOf(constant.MakeFromLiteral(expr.Value, expr.Kind, 0)))
	case *ast.UnaryExpr:
		return unaryScalar(expr.Op, c.scalarValue(expr.X, s), typ)
	case *ast.BinaryExpr:
		left := c.scalarValue(expr.X, s)
		if expr.Op == token.LAND && left.truth() == 1 || expr.Op == token.LOR && left.truth() == 2 {
			return left
		}
		return binaryScalar(expr.Op, left, c.scalarValue(expr.Y, s), typ)
	case *ast.CallExpr:
		if len(expr.Args) == 1 && c.pass.TypesInfo.Types[expr.Fun].IsType() {
			return typ.apply(c.scalarValue(expr.Args[0], s))
		}
		if id, ok := ast.Unparen(expr.Fun).(*ast.Ident); ok {
			if builtin, ok := c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && scalarBuiltinName(builtin.Name()) {
				if len(expr.Args) == 1 && (builtin.Name() == "len" || builtin.Name() == "cap") {
					if length, known := arrayRangeSize(c.pass.TypesInfo.TypeOf(expr.Args[0])); known {
						return scalarOf(constant.MakeInt64(length))
					}
				}
				args := make([]argumentValue, len(expr.Args))
				for i, arg := range expr.Args {
					args[i] = c.argument(arg, s)
				}
				return builtinValue(builtin.Name(), args, typ).scalar
			}
		}

	}
	return scalar{}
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
		if !value.callback {
			value.source = expr
		}
		return value
	}
	if value, known := c.resourceValue(expr, s); known {
		return value
	}
	if context, known := c.testContext(expr, s); known {
		return argumentValue{test: &context}
	}
	if value, known := c.collectionValue(expr, s); known {
		return value
	}
	if value := c.scalarValue(expr, s); value.Kind != constant.Unknown {
		return argumentValue{scalar: value}
	}
	if call, ok := ast.Unparen(expr).(*ast.CallExpr); ok && len(call.Args) == 1 && c.pass.TypesInfo.Types[call.Fun].IsType() && valueIdentityConversion(c.pass.TypesInfo.TypeOf(call)) {
		value := c.argument(call.Args[0], s)
		if !value.callback {
			value.source = expr
		}
		return value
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
	refs := make(map[types.Object]valueReference[types.Object])
	if literal, ok := c.resolve(expr).(*ast.FuncLit); ok {
		used := c.captures[literal.Body]
		for obj := range tests {
			if !used[obj] {
				delete(tests, obj)
			}
		}
		for obj := range values {
			if !used[obj] {
				delete(values, obj)
				continue
			}
			if c.capturedCells[obj] {
				reference, known := s.references[obj]
				if !known && s.frame != nil {
					reference = valueReference[types.Object]{frame: s.frame, key: obj, writable: c.capturedWrites[obj]}
					known = true
				}
				if known {
					refs[obj] = reference
					values[obj] = argumentValue{}
					delete(tests, obj)
				}
			}
		}
	}

	depth := 1
	for _, value := range values {
		depth = max(depth, value.depth()+1)
	}
	// Recursive helpers can manufacture an unbounded chain of new closures.
	// Passing an existing callback through wrappers does not increase depth.
	if depth > maxCallbackDepth {
		return argumentValue{}
	}
	typeArgs := s.typeArgs
	if c.object(expr) != nil {
		typeArgs = specializeTypes(c.typeArguments(expr), s.typeArgs)
	}
	key := fmt.Sprintf("%d[%s]/%v", expr.Pos(), argumentBindingsKey(tests, nil, s.store), typeArgs)
	return argumentValue{local: &boundCallback{expr: expr, tests: tests, values: values, refs: refs, key: key, depth: depth, typeArgs: typeArgs}, source: expr}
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

func argumentBindingsKey(tests map[types.Object]testContext, values map[types.Object]argumentValue, store *valueStore) string {
	var keys []string
	for obj, context := range tests {
		keys = append(keys, fmt.Sprintf("%d:t%s", obj.Pos(), testContextKey(&context)))
	}
	for obj, value := range values {
		keys = append(keys, fmt.Sprintf("%d:%s", obj.Pos(), value.key(store)))
	}
	sort.Strings(keys)
	key := sha256.New()
	for _, entry := range keys {
		fmt.Fprintln(key, entry)
	}
	return hex.EncodeToString(key.Sum(nil))
}

func suiteTypeKey(typ types.Type) string {
	if typ == nil {
		return ""
	}
	return types.TypeString(typ, func(pkg *types.Package) string { return pkg.Path() })
}

func (v argumentValue) key(store *valueStore) string {
	return v.keyAt(0, &dependencyContext{seen: make(map[any]bool), memo: make(map[dependencyKey]string), left: 256, store: store})
}

func (v argumentValue) keyAt(depth int, ctx *dependencyContext) string {
	switch {
	case v.alternatives != nil:
		return "a" + valueDependencies(v, depth, ctx)
	case v.local != nil:
		if v.callback && v.source != nil {
			return fmt.Sprintf("f%s@%d", valueDependencies(v, depth, ctx), v.source.Pos())
		}
		return "f" + valueDependencies(v, depth, ctx)
	case v.remote != nil:
		return "r" + valueDependencies(v, depth, ctx)
	case v.resource != nil:
		return fmt.Sprintf("resource/%c/%p", v.resource.kind, v.resource.owner)
	case v.collection != nil:
		return fmt.Sprintf("c%c/%t/%v/%v", v.collection.Kind, v.collection.Nil, v.collection.Length, v.collection.Capacity)
	case v.test != nil:
		return "t" + testContextKey(v.test)
	default:
		return strconv.Itoa(int(v.scalar.Kind)) + ":" + strconv.Quote(v.scalar.Real) + ":" + strconv.Quote(v.scalar.Imag)
	}
}

func (c *checker) invokeArgument(value argumentValue, s state, args []argumentValue, callbackT *testContext, site ast.Node, spread ...bool) bool {
	if value.alternatives != nil {
		async := s.async
		withArgument(value, s, func(option argumentValue, path state) {
			async = c.invokeArgument(option, path, args, callbackT, site, spread...) || async
		})
		return async
	}
	if value.remote != nil {
		return c.invokeMisuse(value.remote, s, args, callbackT, site, spread...)
	}
	if value.local == nil {
		return s.async
	}
	bound := value.local
	s.typeArgs = bound.typeArgs
	s.tests, s.values = maps.Clone(bound.tests), maps.Clone(bound.values)
	s.references = maps.Clone(bound.refs)
	for obj, reference := range bound.refs {
		value := reference.read(s.store)
		s.values[obj] = value
		delete(s.tests, obj)
		if value.test != nil {
			if s.tests == nil {
				s.tests = make(map[types.Object]testContext)
			}
			s.tests[obj] = *value.test
		}
	}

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
		return c.invokeValues(fn, s, args, callbackT, spread...)
	}
	target, receiver := c.misuseTarget(bound.expr)
	if target == nil {
		return s.async
	}
	closure := &misuseClosure{target: target, source: bound.expr, typeArgs: bound.typeArgs}
	if receiver != nil {
		closure.receiver = c.argument(receiver, s)
	}
	return c.invokeMisuse(closure, s, args, callbackT, site, spread...)
}
