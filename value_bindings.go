package bubblelint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// valueBinding is Go's parallel assignment contract. Both CFG consumers use
// it, including declarations, compound assignments and increment/decrement.
// Multi-result expressions retain their effects without inventing result values.
type valueBinding struct {
	Left  []ast.Expr
	Right []ast.Expr
	Op    token.Token
	Zero  bool
}

func bindingOf(node ast.Node) (valueBinding, bool) {
	switch node := node.(type) {
	case *ast.AssignStmt:
		result := valueBinding{Left: node.Lhs, Right: node.Rhs}
		if node.Tok != token.ASSIGN && node.Tok != token.DEFINE {
			result.Op = map[token.Token]token.Token{
				token.ADD_ASSIGN: token.ADD, token.SUB_ASSIGN: token.SUB, token.MUL_ASSIGN: token.MUL,
				token.QUO_ASSIGN: token.QUO, token.REM_ASSIGN: token.REM, token.AND_ASSIGN: token.AND,
				token.OR_ASSIGN: token.OR, token.XOR_ASSIGN: token.XOR, token.SHL_ASSIGN: token.SHL,
				token.SHR_ASSIGN: token.SHR, token.AND_NOT_ASSIGN: token.AND_NOT,
			}[node.Tok]
		}
		return result, true
	case *ast.ValueSpec:
		result := valueBinding{Right: node.Values, Zero: len(node.Values) == 0}
		for _, name := range node.Names {
			result.Left = append(result.Left, name)
		}
		return result, true
	case *ast.IncDecStmt:
		op := token.ADD
		if node.Tok == token.DEC {
			op = token.SUB
		}
		return valueBinding{Left: []ast.Expr{node.X}, Right: []ast.Expr{&ast.BasicLit{Kind: token.INT, Value: "1"}}, Op: op}, true
	}
	return valueBinding{}, false
}

func (c *checker) trackValue(obj types.Object) bool {
	variable, ok := obj.(*types.Var)
	if !ok || variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope() {
		return false
	}
	return c.assignments[obj] == 1 || !c.escaping[obj]
}

func (c *checker) bindValues(binding valueBinding, s *state) {
	values := c.arguments(binding.Right, *s)
	if binding.Op != token.ILLEGAL {
		left := c.scalarValue(binding.Left[0], *s)
		values[0] = argumentValue{scalar: binaryScalar(binding.Op, left, values[0].scalar, c.scalarType(c.pass.TypesInfo.TypeOf(binding.Left[0]), *s))}
	}
	// Evaluate every RHS before modifying any binding, as in x,y = y,x.
	for i, lhs := range binding.Left {
		id, ok := ast.Unparen(lhs).(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		obj := c.pass.TypesInfo.ObjectOf(id)
		if !c.trackValue(obj) {
			continue
		}
		var value argumentValue
		if binding.Zero {
			value = zeroArgument(obj.Type(), c.pass.TypesSizes)
		} else if len(binding.Left) == len(values) {
			value = values[i]
		}
		if s.values == nil {
			s.values = make(map[types.Object]argumentValue)
		}
		// An explicit unknown shadows syntactic aliases of a value which may
		// subsequently change. Dropping this entry could resurrect a stale alias.
		value = adaptArgument(value, collectionKind(obj.Type()))
		s.values[obj] = value
		if s.frame != nil && c.capturedCells[obj] {
			if s.references == nil {
				s.references = make(map[types.Object]valueReference[types.Object])
			}
			reference, known := s.references[obj]
			if !known {
				reference = valueReference[types.Object]{frame: s.frame, key: obj, writable: c.capturedWrites[obj]}
				s.references[obj] = reference
			}
			s.store.write(reference.location(), value)
		}

		delete(s.tests, obj)
		if value.test != nil {
			if s.tests == nil {
				s.tests = make(map[types.Object]testContext)
			}
			s.tests[obj] = *value.test
		}
	}
}

func (v argumentValue) known() bool {
	return v.collection != nil || v.scalar.Kind != constant.Unknown || v.hasIdentity()
}
