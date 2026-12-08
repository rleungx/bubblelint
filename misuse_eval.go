package bubblelint

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"strings"
)

type misuseClosure struct {
	target   *misuseTarget
	receiver argumentValue
	captures []argumentValue
	key      string
	depth    int
}

type misuseEvaluation struct {
	c     *checker
	site  ast.Node
	left  int
	async bool
}

type misuseCall struct {
	function argumentValue
	args     []argumentValue
}

func (c *checker) invokeMisuse(closure *misuseClosure, s state, args []argumentValue, callbackT *testContext, site ast.Node) bool {
	if c.checks&misuseChecks == 0 {
		return s.async
	}
	eval := &misuseEvaluation{c: c, site: site, left: misuseEvaluationBudget, async: s.async}
	if callbackT != nil {
		args = []argumentValue{{test: callbackT}}
	}
	eval.call(closure, s, args)
	return eval.async
}

func (e *misuseEvaluation) call(closure *misuseClosure, s state, args []argumentValue) {
	e.left--
	if e.left < 0 {
		return
	}
	target := closure.target
	receiver := closure.receiver
	if target.Expression {
		if len(args) == 0 {
			return
		}
		receiver, args = args[0], args[1:]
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
			index := 0
			var context *testContext
			if target.Name == "Test" {
				index, context = 1, &testContext{bubble: true, synctest: true}
			}
			if index < len(args) {
				s.bubble, s.background, s.async = true, false, false
				e.callback(args[index], s, context)
			}
		}
		return
	}
	if target.Testing {
		context := receiver.test
		if context != nil && context.synctest && (target.Name == "Parallel" || target.Name == "Run" || target.Name == "Deadline") {
			e.c.report(e.site, "ST003", "testing.T."+target.Name+" must not be called on the *testing.T provided by synctest.Test through this helper")
		}
		s.async, s.suppressSleep = false, false
		switch target.Name {
		case "Run":
			if len(args) >= 2 {
				e.callback(args[1], s, &testContext{bubble: s.bubble})
			}
		case "Cleanup":
			if context != nil && len(args) >= 1 {
				s.bubble = context.bubble
				e.callback(args[0], s, nil)
			}
		}
		return
	}
	if target.Package == "time" && target.Name == "AfterFunc" && len(args) == 2 || target.Package == "sync" && target.Name == "Go" && len(args) == 1 {
		e.async, s.background = true, true
		e.callback(args[len(args)-1], s, nil)
		return
	}
	if target.Program != nil {
		inputs := map[int]argumentValue{-1: receiver}
		for i, arg := range args {
			inputs[i] = arg
		}
		for i, value := range closure.captures {
			inputs[-2-i] = value
		}
		e.steps(target.Program.Steps, inputs, s, nil)
	}
}

func (e *misuseEvaluation) callback(value argumentValue, s state, context *testContext) {
	if value.remote != nil {
		var args []argumentValue
		if context != nil {
			args = []argumentValue{{test: context}}
		}
		e.call(value.remote, s, args)
	} else if value.local != nil {
		e.c.invokeArgument(value, s, nil, context, e.site)
	}
}

func (e *misuseEvaluation) invoke(call misuseCall, s state) {
	if call.function.remote != nil {
		e.call(call.function.remote, s, call.args)
	} else if call.function.local != nil {
		e.async = e.c.invokeArgument(call.function, s, call.args, nil, e.site) || e.async
	}
}

func (e *misuseEvaluation) prepare(expr *misuseExpression, inputs map[int]argumentValue, s state) misuseCall {
	call := misuseCall{function: e.expression(expr.Left, inputs, s)}
	for _, arg := range expr.Args {
		call.args = append(call.args, e.expression(arg, inputs, s))
	}
	return call
}

func (e *misuseEvaluation) expression(expr *misuseExpression, inputs map[int]argumentValue, s state) argumentValue {
	e.left--
	if expr == nil || e.left < 0 {
		return argumentValue{}
	}
	switch expr.Kind {
	case 'p':
		return inputs[expr.Input]
	case 'b':
		return argumentValue{boolean: expr.Boolean}
	case 'v':
		closure := &misuseClosure{target: expr.Target, depth: 1}
		if expr.Receiver != nil {
			closure.receiver = e.expression(expr.Receiver, inputs, s)
		}
		var key strings.Builder
		fmt.Fprintf(&key, "%p/%s/%s/%t/%t/%s", expr.Target.Program, expr.Target.Package, expr.Target.Name, expr.Target.Testing, expr.Target.Expression, closure.receiver.key())
		for _, capture := range expr.Captures {
			value := e.expression(capture, inputs, s)
			closure.captures = append(closure.captures, value)
			fmt.Fprintf(&key, "/%s", value.key())
			if value.local != nil {
				closure.depth = max(closure.depth, value.local.depth+1)
			}
			if value.remote != nil {
				closure.depth = max(closure.depth, value.remote.depth+1)
			}
		}
		if closure.depth > maxCallbackDepth {
			return argumentValue{}
		}
		closure.key = key.String()
		return argumentValue{remote: closure}
	case 'c':
		e.invoke(e.prepare(expr, inputs, s), s)
	case '!':
		return argumentValue{boolean: invertBoolean(e.expression(expr.Left, inputs, s).boolean)}
	case '&', '|', '=', '~':
		left := e.expression(expr.Left, inputs, s).boolean
		if expr.Kind == '&' && left == 1 || expr.Kind == '|' && left == 2 {
			return argumentValue{boolean: left}
		}
		right := e.expression(expr.Right, inputs, s).boolean
		op := map[byte]token.Token{'&': token.LAND, '|': token.LOR, '=': token.EQL, '~': token.NEQ}[expr.Kind]
		return argumentValue{boolean: combineBooleans(op, left, right)}
	}
	return argumentValue{}
}

func (e *misuseEvaluation) steps(steps []misuseInstruction, inputs map[int]argumentValue, s state, defers []misuseCall) {
	for index, step := range steps {
		e.left--
		if e.left < 0 {
			return
		}
		switch step.Kind {
		case 'x':
			// The remaining body is unresolved, including whether it returns.
			// Preserve preceding effects without executing suffixes or defers.
			return
		case 'i':
			condition := e.expression(step.Expr, inputs, s).boolean
			// Each branch keeps its own return/defers and immutable slots.
			// A shared evaluation budget bounds unknown-condition fanout.
			if condition != 1 {
				next := append(append([]misuseInstruction{}, step.Then...), steps[index+1:]...)
				e.steps(next, maps.Clone(inputs), s, append([]misuseCall{}, defers...))
			}
			if condition != 2 {
				next := append(append([]misuseInstruction{}, step.Else...), steps[index+1:]...)
				e.steps(next, maps.Clone(inputs), s, append([]misuseCall{}, defers...))
			}
			return
		case 'a':
			inputs[step.Slot] = e.expression(step.Expr, inputs, s)
		case 'd':
			defers = append(defers, e.prepare(step.Expr, inputs, s))
		case 'g':
			call := e.prepare(step.Expr, inputs, s)
			worker := s
			e.async, worker.background = true, true
			e.invoke(call, worker)
		case 'r':
			if step.Expr != nil {
				e.expression(step.Expr, inputs, s)
			}
			for i := len(defers) - 1; i >= 0; i-- {
				e.invoke(defers[i], s)
			}
			return
		default:
			e.expression(step.Expr, inputs, s)
		}
	}
	for i := len(defers) - 1; i >= 0; i-- {
		e.invoke(defers[i], s)
	}
}
