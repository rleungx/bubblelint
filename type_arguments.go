package bubblelint

import (
	"go/ast"
	"go/types"
)

// Type arguments are part of a function value's environment, just like value
// captures. Keep their slots in facts and specialize them at the use site;
// a generic conversion must never silently reuse the input's numeric width.
func (c *checker) typeArguments(expr ast.Expr) []scalarType {
	expr = c.resolve(expr)
	switch x := expr.(type) {
	case *ast.IndexExpr:
		expr = x.X
	case *ast.IndexListExpr:
		expr = x.X
	}
	var id *ast.Ident
	switch x := expr.(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	}
	instance, ok := c.pass.TypesInfo.Instances[id]
	if ok {
		arguments := make([]scalarType, instance.TypeArgs.Len())
		for i := range arguments {
			arguments[i] = scalarTypeOf(instance.TypeArgs.At(i), c.pass.TypesSizes)
		}
		return arguments
	}
	// A method's type parameters belong to its receiver; method selections
	// carry the instantiated receiver rather than a TypesInfo.Instance.
	if selector, ok := expr.(*ast.SelectorExpr); ok {
		if selection := c.pass.TypesInfo.Selections[selector]; selection != nil {
			receiver := types.Unalias(selection.Recv())
			if pointer, ok := receiver.(*types.Pointer); ok {
				receiver = types.Unalias(pointer.Elem())
			}
			if named, ok := receiver.(*types.Named); ok {
				arguments := make([]scalarType, named.TypeArgs().Len())
				for i := range arguments {
					arguments[i] = scalarTypeOf(named.TypeArgs().At(i), c.pass.TypesSizes)
				}
				return arguments
			}
		}
	}
	return nil
}

func specializeTypes(arguments, outer []scalarType) []scalarType {
	result := make([]scalarType, len(arguments))
	for i, argument := range arguments {
		result[i] = argument.specialize(outer)
	}
	return result
}

func (c *checker) scalarType(typ types.Type, s state) scalarType {
	return scalarTypeOf(typ, c.pass.TypesSizes).specialize(s.typeArgs)
}
