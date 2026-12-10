package bubblelint

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
)

// Identity is bounded by the call site and imported operation. Repeated
// executions of one site may share an identity; this loses coverage without
// inventing a distinction between two executions of the same bubble.
type bubbleIdentity struct {
	site   ast.Node
	target *misuseTarget
}

type bubbleResource struct {
	kind  byte // c: channel, t: Timer, k: Ticker
	owner *bubbleIdentity
}

func (c *checker) bubbleIdentity(site ast.Node, target *misuseTarget) *bubbleIdentity {
	key := bubbleIdentity{site, target}
	if c.bubbles == nil {
		c.bubbles = make(map[bubbleIdentity]*bubbleIdentity)
	}
	if c.bubbles[key] == nil {
		c.bubbles[key] = &key
	}
	return c.bubbles[key]
}

func resourceKind(path, name string) byte {
	if path != "time" {
		return 0
	}
	switch name {
	case "After", "Tick":
		return 'c'
	case "NewTimer", "AfterFunc":
		return 't'
	case "NewTicker":
		return 'k'
	}
	return 0
}

func newBubbleResource(kind byte, s state) argumentValue {
	if kind == 0 || !s.bubble || s.bubbleID == nil {
		return argumentValue{}
	}
	return argumentValue{resource: &bubbleResource{kind: kind, owner: s.bubbleID}}
}

func (c *checker) resourceValue(expr ast.Expr, s state) (argumentValue, bool) {
	if c.checks&checkST004 == 0 {
		return argumentValue{}, false
	}
	expr = ast.Unparen(expr)
	if id, ok := expr.(*ast.Ident); ok {
		if builtin, ok := c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "close" {
			return argumentValue{remote: &misuseClosure{target: &misuseTarget{Package: "builtin", Name: "close"}}}, true
		}
	}
	if target, receiver := c.misuseTarget(expr); target != nil && target.Package == "time" && (target.Name == "Stop" || target.Name == "Reset") {
		closure := &misuseClosure{target: target}
		if receiver != nil {
			closure.receiver = c.argument(receiver, s)
		}
		closure.key = fmt.Sprintf("time/%s/%t/%s", target.Name, target.Expression, closure.receiver.key(s.store))
		return argumentValue{remote: closure}, true
	}
	if call, ok := expr.(*ast.CallExpr); ok {
		if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
			if builtin, ok := c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "make" && collectionKind(c.pass.TypesInfo.TypeOf(call)) == 'c' {
				return newBubbleResource('c', s), true
			}
		}
		if fn := c.object(call.Fun); fn != nil && fn.Pkg() != nil {
			kind := resourceKind(fn.Pkg().Path(), fn.Name())
			if kind != 0 {
				// Tick returns nil for a nonpositive duration. NewTicker panics.
				if fn.Name() == "Tick" || fn.Name() == "NewTicker" {
					if len(call.Args) == 0 {
						return argumentValue{}, true
					}
					value := c.scalarValue(call.Args[0], s)
					if value.Kind == constant.Unknown || constant.Sign(value.value()) <= 0 {
						return argumentValue{}, true
					}
				}
				return newBubbleResource(kind, s), true
			}
		}
	}
	// C is writable, so only project a freshly constructed timer's channel.
	// A stored timer can have its C replaced through aliases or opaque calls.
	if selector, ok := expr.(*ast.SelectorExpr); ok && selector.Sel.Name == "C" {
		if c.freshTimerChannel(selector.X) {
			value := c.argument(selector.X, s)
			if value.resource != nil && (value.resource.kind == 't' || value.resource.kind == 'k') {
				return argumentValue{resource: &bubbleResource{kind: 'c', owner: value.resource.owner}}, true
			}
		}
	}
	return argumentValue{}, false
}

func (c *checker) freshTimerChannel(expr ast.Expr) bool {
	call, ok := ast.Unparen(expr).(*ast.CallExpr)
	if !ok {
		return false
	}
	fn := c.object(call.Fun)
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == "time" &&
		(fn.Name() == "NewTimer" || fn.Name() == "NewTicker")
}

func (c *checker) checkResource(value argumentValue, s state, site ast.Node, operation string) {
	if c.checks&checkST004 == 0 || s.bubble && s.bubbleID == nil || s.store != nil && !s.store.exit.continues() {
		return
	}
	// Do not turn a known/unknown return join into a definite ownership claim.
	if value.alternatives != nil {
		for _, option := range value.alternatives.values {
			if option.resource == nil || option.resource.owner == s.bubbleID {
				return
			}
		}
		if len(value.alternatives.values) == 0 {
			return
		}
		value = value.alternatives.values[0]
	}
	if value.resource != nil && value.resource.owner != nil && value.resource.owner != s.bubbleID {
		c.report(site, "ST004", operation+" uses a resource outside the synctest bubble that created it")
	}
}

// Skip ownership claims when argument effects change an operand's identity.
// Go does not order plain variable reads relative to calls in other operands.
func (c *checker) prepareTimerCall(call *ast.CallExpr, s *state) (argumentValue, []argumentValue, bool) {
	if c.checks&checkST004 == 0 {
		return argumentValue{}, nil, false
	}
	function := c.argument(call.Fun, *s)
	if function.remote == nil {
		return argumentValue{}, nil, false
	}
	target := function.remote.target
	if target.Package != "time" || target.Name != "Stop" && target.Name != "Reset" {
		return argumentValue{}, nil, false
	}
	c.walk(call.Fun, s)
	function = c.argument(call.Fun, *s)
	var args []argumentValue
	for _, arg := range call.Args {
		if !s.store.exit.continues() {
			break
		}
		c.walk(arg, s)
		args = append(args, c.argument(arg, *s))
	}
	if function.key(s.store) != c.argument(call.Fun, *s).key(s.store) {
		function = argumentValue{}
	}
	for i := range args {
		if args[i].key(s.store) != c.argument(call.Args[i], *s).key(s.store) {
			args[i] = argumentValue{}
		}
	}
	return function, args, true
}

func (c *checker) checkResourceCall(call *ast.CallExpr, s state) {
	if c.checks&checkST004 == 0 {
		return
	}
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
		if builtin, ok := c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "close" && len(call.Args) == 1 {
			c.checkResource(c.argument(call.Args[0], s), s, call, "close")
		}
	}
	method, receiver, _ := c.methodCall(call)
	if timerOperation(method) {
		c.checkResource(c.argument(receiver, s), s, call, "time."+method.Name())
	}
}

func timerOperation(fn *types.Func) bool {
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == "time" &&
		(fn.Name() == "Stop" || fn.Name() == "Reset") && fn.Type().(*types.Signature).Recv() != nil
}
