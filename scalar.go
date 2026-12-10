package bubblelint

import (
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"strings"
	"unicode/utf8"
)

// scalar is a bounded, serializable constant domain shared by local flow and
// imported facts. Unknown is its zero value; no runtime object identity is
// inferred from a scalar. Exact rational components avoid float text rounding.
type scalar struct {
	Kind constant.Kind
	Real string
	Imag string
}

const scalarTextLimit = 4096

func scalarOf(value constant.Value) scalar {
	if value == nil || value.Kind() == constant.Unknown {
		return scalar{}
	}
	result := scalar{Kind: value.Kind()}
	switch result.Kind {
	case constant.String:
		result.Real = constant.StringVal(value)
	case constant.Complex:
		result.Real, result.Imag = constant.Real(value).ExactString(), constant.Imag(value).ExactString()
	default:
		result.Real = value.ExactString()
	}
	if len(result.Real)+len(result.Imag) > scalarTextLimit {
		return scalar{}
	}
	return result
}

func (s scalar) value() constant.Value {
	number := func(text string, kind token.Token) constant.Value {
		if numerator, denominator, found := strings.Cut(text, "/"); found {
			return constant.BinaryOp(constant.MakeFromLiteral(numerator, token.FLOAT, 0), token.QUO, constant.MakeFromLiteral(denominator, token.FLOAT, 0))
		}
		return constant.MakeFromLiteral(text, kind, 0)
	}
	switch s.Kind {
	case constant.Bool:
		return constant.MakeBool(s.Real == "true")
	case constant.String:
		return constant.MakeString(s.Real)
	case constant.Int:
		return number(s.Real, token.INT)
	case constant.Float:
		return number(s.Real, token.FLOAT)
	case constant.Complex:
		return constant.BinaryOp(number(s.Real, token.FLOAT), token.ADD, constant.MakeImag(number(s.Imag, token.FLOAT)))
	}
	return constant.MakeUnknown()
}

func (s scalar) truth() byte {
	if s.Kind == scalarBlocked {
		return 3
	}
	if s.Kind == constant.Bool {
		if s.Real == "true" {
			return 2
		}
		return 1
	}
	return 0
}

type scalarType struct {
	Kind    types.BasicKind
	Bits    uint
	Param   int // one-based type parameter slot, resolved at instantiation
	Unknown bool
}

func scalarTypeOf(typ types.Type, sizes types.Sizes) scalarType {
	if typ == nil {
		return scalarType{}
	}
	if parameter, ok := types.Unalias(typ).(*types.TypeParam); ok {
		return scalarType{Param: parameter.Index() + 1}
	}
	basic, ok := typ.Underlying().(*types.Basic)
	if !ok {
		return scalarType{}
	}
	result := scalarType{Kind: basic.Kind()}
	if basic.Info()&types.IsUntyped == 0 && basic.Info()&types.IsInteger != 0 {
		result.Bits = uint(sizes.Sizeof(typ) * 8)
	}
	return result
}

func (t scalarType) apply(s scalar) scalar {
	if t.Param != 0 || t.Unknown {
		return scalar{}
	}
	if s.Kind == constant.Unknown || t.Kind == types.Invalid {
		return s
	}
	value := s.value()
	switch t.Kind {
	case types.Bool, types.UntypedBool:
		if s.Kind == constant.Bool {
			return s
		}
	case types.String, types.UntypedString:
		if s.Kind == constant.String {
			return s
		}
		if s.Kind == constant.Int {
			n, ok := constant.Int64Val(value)
			if !ok || n < 0 || n > utf8.MaxRune || !utf8.ValidRune(rune(n)) {
				return scalarOf(constant.MakeString(string(utf8.RuneError)))
			}
			return scalarOf(constant.MakeString(string(rune(n))))
		}
	case types.Int, types.Int8, types.Int16, types.Int32, types.Int64, types.Uint, types.Uint8, types.Uint16, types.Uint32, types.Uint64, types.Uintptr, types.UntypedInt, types.UntypedRune:
		if s.Kind != constant.Int && s.Kind != constant.Float {
			return scalar{}
		}
		// A run-time float conversion truncates; constant.ToInt alone would
		// discard a known fractional value instead of performing that conversion.
		value = constant.BinaryOp(constant.Num(value), token.QUO_ASSIGN, constant.Denom(value))
		if t.Bits != 0 {
			modulus := constant.Shift(constant.MakeInt64(1), token.SHL, t.Bits)
			value = constant.BinaryOp(value, token.REM, modulus)
			if constant.Sign(value) < 0 {
				value = constant.BinaryOp(value, token.ADD, modulus)
			}
			if t.Kind >= types.Int && t.Kind <= types.Int64 && constant.Compare(value, token.GEQ, constant.Shift(constant.MakeInt64(1), token.SHL, t.Bits-1)) {
				value = constant.BinaryOp(value, token.SUB, modulus)
			}
		}
		return scalarOf(value)
	case types.Float32, types.Float64:
		n, _ := constant.Float64Val(constant.ToFloat(value))
		if t.Kind == types.Float32 {
			n = float64(float32(n))
		}
		if !math.IsNaN(n) && !math.IsInf(n, 0) {
			return scalarOf(constant.MakeFloat64(n))
		}
	case types.Complex64, types.Complex128:
		kind := types.Float64
		if t.Kind == types.Complex64 {
			kind = types.Float32
		}
		real := (scalarType{Kind: kind}).apply(scalarOf(constant.Real(value)))
		imag := (scalarType{Kind: kind}).apply(scalarOf(constant.Imag(value)))
		if real.Kind != constant.Unknown && imag.Kind != constant.Unknown {
			return scalarOf(constant.BinaryOp(real.value(), token.ADD, constant.MakeImag(imag.value())))
		}
	case types.UntypedFloat, types.UntypedComplex:
		return s
	}
	return scalar{}
}

func (t scalarType) specialize(arguments []scalarType) scalarType {
	if t.Param == 0 {
		return t
	}
	if t.Param <= len(arguments) {
		return arguments[t.Param-1]
	}
	return scalarType{Unknown: true}
}

func zeroScalar(typ types.Type, sizes types.Sizes) scalar {
	t := scalarTypeOf(typ, sizes)
	switch t.Kind {
	case types.Bool:
		return scalarOf(constant.MakeBool(false))
	case types.String:
		return scalarOf(constant.MakeString(""))
	case types.Invalid:
		return scalar{}
	}
	return t.apply(scalarOf(constant.MakeInt64(0)))
}

func unaryScalar(op token.Token, value scalar, typ scalarType) scalar {
	if value.Kind == constant.Unknown {
		return scalar{}
	}
	switch op {
	case token.NOT, token.ADD, token.SUB, token.XOR:
		return typ.apply(scalarOf(constant.UnaryOp(op, value.value(), 0)))
	}
	return scalar{}
}

func binaryScalar(op token.Token, left, right scalar, typ scalarType) scalar {
	if op == token.LAND || op == token.LOR {
		return scalarOf(booleanConstant(combineBooleans(op, left.truth(), right.truth())))
	}
	if left.Kind == constant.Unknown || right.Kind == constant.Unknown {
		return scalar{}
	}
	x, y := left.value(), right.value()
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return scalarOf(constant.MakeBool(constant.Compare(x, op, y)))
	case token.SHL, token.SHR:
		count, ok := constant.Uint64Val(constant.ToInt(y))
		if !ok {
			return scalar{}
		}
		if count > 1024 {
			if typ.Bits == 0 {
				return scalar{}
			}
			if op == token.SHR && constant.Sign(x) < 0 {
				return typ.apply(scalarOf(constant.MakeInt64(-1)))
			}
			return typ.apply(scalarOf(constant.MakeInt64(0)))
		}
		return typ.apply(scalarOf(constant.Shift(x, op, uint(count))))
	case token.QUO, token.REM:
		if constant.Compare(y, token.EQL, constant.MakeInt64(0)) {
			return scalar{}
		}
	case token.ADD:
		if left.Kind == constant.String && len(left.Real)+len(right.Real) > scalarTextLimit {
			return scalar{}
		}
	}
	if typ.Kind == types.Invalid {
		// Arithmetic on type parameters has no single width/overflow model.
		return scalar{}
	}
	if op == token.QUO && left.Kind == constant.Int && right.Kind == constant.Int {
		op = token.QUO_ASSIGN
	}
	return typ.apply(scalarOf(constant.BinaryOp(x, op, y)))
}

func booleanConstant(truth byte) constant.Value {
	if truth == 0 {
		return constant.MakeUnknown()
	}
	return constant.MakeBool(truth == 2)
}

func valueIdentityConversion(typ types.Type) bool {
	if typ == nil {
		return false
	}
	switch typ.Underlying().(type) {
	case *types.Signature, *types.Pointer, *types.Chan:
		return true
	}
	return false
}

func scalarBuiltin(name string, args []scalar, typ scalarType) scalar {
	for _, arg := range args {
		if arg.Kind == constant.Unknown {
			return scalar{}
		}
	}
	switch name {
	case "len":
		if len(args) == 1 && args[0].Kind == constant.String {
			return scalarOf(constant.MakeInt64(int64(len(args[0].Real))))
		}
	case "real", "imag":
		if len(args) == 1 {
			value := constant.Real(args[0].value())
			if name == "imag" {
				value = constant.Imag(args[0].value())
			}
			return typ.apply(scalarOf(value))
		}
	case "complex":
		if len(args) == 2 {
			return typ.apply(scalarOf(constant.BinaryOp(args[0].value(), token.ADD, constant.MakeImag(args[1].value()))))
		}
	case "min", "max":
		if len(args) == 0 {
			return scalar{}
		}
		result := args[0]
		for _, arg := range args[1:] {
			op := token.LSS
			if name == "max" {
				op = token.GTR
			}
			if constant.Compare(arg.value(), op, result.value()) {
				result = arg
			}
		}
		return typ.apply(result)
	}
	return scalar{}
}

func scalarBuiltinName(name string) bool {
	switch name {
	case "len", "cap", "real", "imag", "complex", "min", "max":
		return true
	}
	return false
}
