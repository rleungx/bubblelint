package bubblelint

import (
	"go/ast"
	"go/constant"
	"go/types"
)

// collection carries header properties, not mutable element contents. A slice
// header copied into a parameter keeps its length; a nonnil map/channel does
// not establish an iteration count because other references can change it.
type collection struct {
	Kind     byte // s: slice, a: array, m: map, c: channel, p: pointer, f: function, n: untyped nil
	Length   scalar
	Capacity scalar
	Nil      bool
}

func collectionKind(typ types.Type) byte {
	if typ == nil {
		return 0
	}
	switch typ.Underlying().(type) {
	case *types.Slice:
		return 's'
	case *types.Array:
		return 'a'
	case *types.Map:
		return 'm'
	case *types.Chan:
		return 'c'
	case *types.Pointer:
		return 'p'
	case *types.Signature:
		return 'f'
	}
	return 0
}

func integerScalar(n int64) scalar { return scalarOf(constant.MakeInt64(n)) }

func zeroArgument(typ types.Type, sizes types.Sizes) argumentValue {
	value := argumentValue{scalar: zeroScalar(typ, sizes)}
	if kind := collectionKind(typ); kind != 0 {
		value.collection = &collection{Kind: kind, Length: integerScalar(0), Capacity: integerScalar(0), Nil: true}
		if kind == 'a' {
			length, _ := arrayRangeSize(typ)
			value.collection.Length, value.collection.Capacity, value.collection.Nil = integerScalar(length), integerScalar(length), false
		}
	}
	return value
}

func adaptArgument(value argumentValue, kind byte) argumentValue {
	if value.collection != nil && value.collection.Kind == 'n' && kind != 0 {
		copy := *value.collection
		copy.Kind = kind
		value.collection = &copy
	}
	return value
}

func packArguments(args []argumentValue, count int, variadic, spread bool) []argumentValue {
	if !variadic || spread || count == 0 {
		return args
	}
	fixed := count - 1
	if len(args) < fixed {
		return args
	}
	length := len(args) - fixed
	packed := append([]argumentValue{}, args[:fixed]...)
	return append(packed, argumentValue{collection: &collection{Kind: 's', Length: integerScalar(int64(length)), Capacity: integerScalar(int64(length)), Nil: length == 0}})
}

func builtinValue(name string, args []argumentValue, typ scalarType) argumentValue {
	if len(args) == 1 && args[0].collection != nil {
		value := args[0].collection
		if name == "len" {
			return argumentValue{scalar: value.Length}
		}
		if name == "cap" {
			return argumentValue{scalar: value.Capacity}
		}
	}
	values := make([]scalar, len(args))
	for i, arg := range args {
		values[i] = arg.scalar
	}
	return argumentValue{scalar: scalarBuiltin(name, values, typ)}
}

func (c *checker) literalLength(expr *ast.CompositeLit) scalar {
	length, index := int64(0), int64(0)
	for _, element := range expr.Elts {
		if keyed, ok := element.(*ast.KeyValueExpr); ok {
			key, ok := constant.Int64Val(c.pass.TypesInfo.Types[keyed.Key].Value)
			if !ok {
				return scalar{}
			}
			index = key
		}
		index++
		if index > length {
			length = index
		}
	}
	return integerScalar(length)
}

func (c *checker) collectionValue(expr ast.Expr, s state) (argumentValue, bool) {
	expr = c.resolveValue(expr)
	if c.pass.TypesInfo.Types[expr].IsNil() {
		return argumentValue{collection: &collection{Kind: 'n', Nil: true, Length: integerScalar(0), Capacity: integerScalar(0)}}, true
	}
	if id, ok := expr.(*ast.Ident); ok {
		obj := c.pass.TypesInfo.ObjectOf(id)
		if _, zero := c.zeroValues[obj]; zero && c.trackValue(obj) && c.assignments[obj] == 1 {
			value := zeroArgument(obj.Type(), c.pass.TypesSizes)
			return value, value.collection != nil
		}
	}
	kind := collectionKind(c.pass.TypesInfo.TypeOf(expr))
	switch expr := expr.(type) {
	case *ast.CompositeLit:
		if kind == 's' || kind == 'a' {
			length := c.literalLength(expr)
			if kind == 'a' {
				n, _ := arrayRangeSize(c.pass.TypesInfo.TypeOf(expr))
				length = integerScalar(n)
			}
			return argumentValue{collection: &collection{Kind: kind, Length: length, Capacity: length}}, true
		}
	case *ast.CallExpr:
		if id, ok := ast.Unparen(expr.Fun).(*ast.Ident); ok {
			if builtin, ok := c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "make" && kind == 's' && len(expr.Args) >= 2 {
				length := c.scalarValue(expr.Args[1], s)
				capacity := length
				if len(expr.Args) == 3 {
					capacity = c.scalarValue(expr.Args[2], s)
				}
				return argumentValue{collection: &collection{Kind: kind, Length: length, Capacity: capacity}}, true
			}
		}
	}
	return argumentValue{}, false
}

func rangeValue(value argumentValue, first bool) scalar {
	if header := value.collection; header != nil {
		if header.Kind == 'c' && header.Nil {
			return scalar{Kind: scalarBlocked}
		}
		if header.Kind == 's' || header.Kind == 'a' || (header.Kind == 'm' && header.Nil) || header.Kind == 'n' {
			return rangePredicate(header.Length, first)
		}
		return scalar{}
	}
	return rangePredicate(value.scalar, first)
}

// Reserve a control outcome for a nil-channel range, which neither enters nor
// exits. It is never a Go value and never escapes a branch predicate.
const scalarBlocked constant.Kind = -1
