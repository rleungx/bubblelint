package bubblelint

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"strings"
)

type misuseClosure struct {
	target   *misuseTarget
	source   ast.Expr // present only for a primitive referenced in the current package
	receiver argumentValue
	captures []argumentValue
	refs     []valueReference[int]
	key      string
	depth    int
	typeArgs []scalarType
}

type misuseEvaluation struct {
	c          *checker
	site       ast.Node
	left       int
	async      bool
	frame      *valueFrame[int]
	references map[int]valueReference[int]
	typeArgs   []scalarType
}

type misuseCall struct {
	function argumentValue
	args     []argumentValue
	spread   bool
	exit     callExit
}

func (c *checker) invokeMisuse(closure *misuseClosure, s state, args []argumentValue, callbackT *testContext, site ast.Node, spread ...bool) bool {
	if c.checks == 0 {
		return s.async
	}
	if s.store == nil {
		s.store = newValueStore()
	}
	eval := &misuseEvaluation{c: c, site: site, left: misuseEvaluationBudget, async: s.async}
	if callbackT != nil {
		args = []argumentValue{{test: callbackT}}
		s.finishing = callbackT.owner
	} else {
		s.finishing = nil
	}
	eval.call(closure, s, args, len(spread) > 0 && spread[0])
	return eval.async
}

func (e *misuseEvaluation) call(closure *misuseClosure, s state, args []argumentValue, spread ...bool) {
	e.left--
	if e.left < 0 {
		return
	}
	target := closure.target
	if target.Exit != 0 {
		s.store.exit = target.Exit
		return
	}
	receiver := closure.receiver
	if target.Expression {
		if len(args) == 0 {
			return
		}
		receiver, args = args[0], args[1:]
	}
	if target.Package == "builtin" && target.Name == "close" && len(args) == 1 {
		e.c.checkResource(args[0], s, e.site, "close")
		return
	}
	if target.Package == "time" && (target.Name == "Stop" || target.Name == "Reset") {
		e.c.checkResource(receiver, s, e.site, "time."+target.Name)
	}
	if target.Package == "testing/synctest" {
		switch target.Name {
		case "Wait", "Sleep":
			if !s.bubble {
				e.c.report(e.site, "ST001", "synctest."+target.Name+" is called outside a synctest bubble through this helper")
			}
		case "Test", "Run":
			if s.bubble {
				e.c.report(e.site, "ST002", "cannot start a synctest bubble from inside another bubble through this helper")
			}
			s.bubbleID = e.c.bubbleIdentity(e.site, target)
			index := 0
			var context *testContext
			if target.Name == "Test" {
				index, context = 1, e.c.ownedTest(e.site.Pos(), true, true, s.bubbleID)
			}
			if index < len(args) {
				s.bubble, s.background, s.async = true, false, false
				e.callback(args[index], s, context)
			}
		}
		return
	}
	if target.Testing {
		e.c.testingCall(target.Name, receiver, args, s, e.site, func(value argumentValue, path state, context *testContext) {
			e.callback(value, path, context)
		})
		return
	}
	if target.Package == "time" && target.Name == "Sleep" && closure.source != nil && e.c.checks&checkST100 != 0 && s.async && !s.bubble && !s.background && !s.suppressMigration && !s.suppressSleep && e.c.supportsSynctest() {
		if call, ok := e.site.(*ast.CallExpr); ok && e.c.positiveSleep(call) {
			e.c.report(call, "ST100", "consider synctest.Test and explicit synchronization for this sleep after starting asynchronous work; verify bubble compatibility", e.c.migrationFixes[call]...)
		}
	}
	if target.Package == "context" && target.Name == "AfterFunc" {
		e.async = true
		if len(args) == 2 {
			concurrentValue(args[1], s.store)
		}
		return
	}
	if target.Package == "time" && target.Name == "AfterFunc" && len(args) == 2 || target.Package == "sync" && target.Name == "Go" && len(args) == 1 {
		e.async, s.background = true, true
		e.callback(args[len(args)-1], s, nil, true)
		return
	}
	if target.Program != nil {
		previousTypes := e.typeArgs
		e.typeArgs = closure.typeArgs
		defer func() { e.typeArgs = previousTypes }()
		args = packArguments(args, len(target.Program.Params), target.Program.Variadic, len(spread) > 0 && spread[0])
		inputs := map[int]argumentValue{-1: receiver}
		references := make(map[int]valueReference[int])
		for i, arg := range args {
			if i < len(target.Program.Params) {
				arg = adaptArgument(arg, target.Program.Params[i])
			}
			if arg.depth() > 0 {
				arg.callback = true
			}
			inputs[i] = arg
		}
		for i, value := range closure.captures {
			if i < len(closure.refs) && closure.refs[i].frame != nil {
				value = closure.refs[i].read(s.store)
				references[-2-i] = closure.refs[i]
			}
			inputs[-2-i] = value
		}
		e.program(target.Program, inputs, references, s)
	}
}

func (e *misuseEvaluation) callback(value argumentValue, s state, context *testContext, future ...bool) {
	s.finishing = nil
	if context != nil {
		s.finishing = context.owner
	}
	if len(future) > 0 && future[0] {
		value = concurrentValue(value, s.store)
	}
	withArgument(value, s, func(option argumentValue, path state) {
		if option.remote != nil {
			var args []argumentValue
			if context != nil {
				args = []argumentValue{{test: context}}
			}
			e.call(option.remote, path, args)
		} else if option.local != nil {
			e.c.invokeArgument(option, path, nil, context, callbackSite(option))
		}
	})
}

func (e *misuseEvaluation) invoke(call misuseCall, s state) {
	e.invokeWithRecovery(call, s, false)
}

func (e *misuseEvaluation) invokeWithRecovery(call misuseCall, s state, recoverable bool) {
	if !s.store.exit.continues() {
		return
	}
	s.finishing = nil
	s.recoverable = recoverable
	withArgument(call.function, s, func(option argumentValue, path state) {
		if option.remote != nil {
			e.call(option.remote, path, call.args, call.spread)
		} else if option.local != nil {
			e.async = e.c.invokeArgument(option, path, call.args, nil, callbackSite(option), call.spread) || e.async
		}
	})
	if call.exit != 0 {
		s.store.exit = call.exit
	}
}

func (e *misuseEvaluation) prepare(expr *misuseExpression, inputs map[int]argumentValue, s state) misuseCall {
	call := misuseCall{function: e.expression(expr.Left, inputs, s), exit: expr.Exit, spread: expr.Spread}
	for _, arg := range expr.Args {
		call.args = append(call.args, e.expression(arg, inputs, s))
	}
	if call.function.remote != nil {
		target := call.function.remote.target
		if target.Package == "time" && (target.Name == "Stop" || target.Name == "Reset") {
			if expr.Left.Kind == 'p' || expr.Left.Kind == 'v' && (expr.Left.Receiver == nil || expr.Left.Receiver.Kind == 'p') {
				if call.function.key(s.store) != e.expression(expr.Left, inputs, s).key(s.store) {
					call.function = argumentValue{}
				}
			}
			for i, arg := range expr.Args {
				if arg.Kind == 'p' && call.args[i].key(s.store) != e.expression(arg, inputs, s).key(s.store) {
					call.args[i] = argumentValue{}
				}
			}
		}
	}
	return call
}

func (e *misuseEvaluation) expression(expr *misuseExpression, inputs map[int]argumentValue, s state) argumentValue {
	e.left--
	if expr == nil || e.left < 0 || !s.store.exit.continues() {
		return argumentValue{}
	}
	switch expr.Kind {
	case 'p':
		if reference, shared := e.references[expr.Input]; shared {
			return reference.read(s.store)
		}
		return inputs[expr.Input]
	case 's':
		return argumentValue{scalar: expr.Type.specialize(e.typeArgs).apply(expr.Scalar), collection: expr.Collection}
	case 'R':
		if s.recoverable {
			s.store.recovered = true
		}
	case 'v':
		closure := &misuseClosure{target: expr.Target, depth: 1}
		closure.typeArgs = specializeTypes(expr.Target.TypeArgs, e.typeArgs)
		if expr.Target.CaptureTypes {
			closure.typeArgs = e.typeArgs
		}
		if expr.Receiver != nil {
			closure.receiver = e.expression(expr.Receiver, inputs, s)
		}
		var key strings.Builder
		fmt.Fprintf(&key, "%p/%s/%s/%t/%t/%s/%v", expr.Target.Program, expr.Target.Package, expr.Target.Name, expr.Target.Testing, expr.Target.Expression, closure.receiver.key(s.store), closure.typeArgs)
		for _, capture := range expr.Captures {
			value := e.expression(capture, inputs, s)
			reference := valueReference[int]{}
			if capture.Reference && e.frame != nil {
				reference = e.references[capture.Input]
				reference.writable = capture.Writable
				value = argumentValue{}
			}
			closure.refs = append(closure.refs, reference)
			closure.captures = append(closure.captures, value)
			fmt.Fprintf(&key, "/%s", value.key(s.store))
			closure.depth = max(closure.depth, value.depth()+1)
		}
		if closure.depth > maxCallbackDepth {
			return argumentValue{}
		}
		closure.key = key.String()
		return argumentValue{remote: closure}
	case 'q':
		for _, child := range expr.Args {
			e.expression(child, inputs, s)
		}
	case 'c':
		call := e.prepare(expr, inputs, s)
		e.invoke(call, s)
		if call.function.remote != nil {
			target := call.function.remote.target
			kind := resourceKind(target.Package, target.Name)
			if kind != 0 {
				if target.Name == "Tick" || target.Name == "NewTicker" {
					if len(call.args) == 0 || call.args[0].scalar.Kind == constant.Unknown || constant.Sign(call.args[0].scalar.value()) <= 0 {
						return argumentValue{}
					}
				}
				return newBubbleResource(kind, s)
			}
		}
	case 'N':
		for _, arg := range expr.Args {
			e.expression(arg, inputs, s)
		}
		return newBubbleResource('c', s)
	case 'h':
		value := e.expression(expr.Left, inputs, s)
		e.expression(expr.Right, inputs, s)
		if expr.Left != nil && expr.Left.Kind == 'p' && value.key(s.store) != e.expression(expr.Left, inputs, s).key(s.store) {
			return argumentValue{}
		}
		e.c.checkResource(value, s, e.site, expr.Builtin)
	case 'H':
		value := e.expression(expr.Left, inputs, s)
		if value.resource != nil && (value.resource.kind == 't' || value.resource.kind == 'k') {
			return argumentValue{resource: &bubbleResource{kind: 'c', owner: value.resource.owner}}
		}
	case 'u':
		return argumentValue{scalar: unaryScalar(expr.Op, e.expression(expr.Left, inputs, s).scalar, expr.Type.specialize(e.typeArgs))}
	case 'o':
		left := e.expression(expr.Left, inputs, s).scalar
		if expr.Op == token.LAND && left.truth() == 1 || expr.Op == token.LOR && left.truth() == 2 {
			return argumentValue{scalar: left}
		}
		right := e.expression(expr.Right, inputs, s).scalar
		return argumentValue{scalar: binaryScalar(expr.Op, left, right, expr.Type.specialize(e.typeArgs))}
	case 't':
		value := e.expression(expr.Left, inputs, s)
		if expr.Identity {
			return value
		}
		return argumentValue{scalar: expr.Type.specialize(e.typeArgs).apply(value.scalar)}
	case 'C':
		args := make([]argumentValue, len(expr.Args))
		for i, arg := range expr.Args {
			args[i] = e.expression(arg, inputs, s)
		}
		if expr.Builtin == "make" {
			length := args[0].scalar
			capacity := length
			if len(args) > 1 {
				capacity = args[1].scalar
			}
			return argumentValue{collection: &collection{Kind: 's', Length: length, Capacity: capacity}}
		}
		return argumentValue{collection: expr.Collection}
	case 'B':
		args := make([]argumentValue, len(expr.Args))
		for i, arg := range expr.Args {
			args[i] = e.expression(arg, inputs, s)
		}
		return builtinValue(expr.Builtin, args, expr.Type.specialize(e.typeArgs))
	case 'r':
		return argumentValue{scalar: rangeValue(e.expression(expr.Left, inputs, s), expr.Op == token.GTR)}
	case 'k':
		e.expression(expr.Left, inputs, s)
		return argumentValue{scalar: expr.Scalar}

	}
	return argumentValue{}
}

func callbackSite(value argumentValue) ast.Node {
	if value.source != nil {
		return value.source
	}
	return value.local.expr
}
