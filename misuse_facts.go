package bubblelint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"reflect"
	"sort"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/cfg"
)

// Misuse facts describe bounded helper protocols, independently of the more
// expensive migration proofs. Positions and compiler objects stay in their
// owning pass; imported diagnostics are attached to the caller's expression.
type misuseFact struct{ Program *misuseProgram }

const (
	misuseSummaryBudget    = 128
	misuseEvaluationBudget = 256
)

func (*misuseFact) AFact() {}

type misuseProgram struct {
	Blocks   []misuseBlock
	Params   []byte
	Cells    []int // mutable locals shared with a closure; other slots stay in the CFG bindings
	Variadic bool
	Size     int
}

// Control flow is serialized from the same CFG used for local checks. A block
// contains only evaluation effects; branches, loops and returns are graph edges.
type misuseBlock struct {
	Steps      []misuseInstruction
	Condition  *misuseExpression
	Successors []int
	Exit       bool // a reachable return, panic or Goexit runs pending defers
}

type misuseInstruction struct {
	Kind     byte // e: expression, a: parallel binding, d: defer, g: go, x: unresolved effect
	Expr     *misuseExpression
	Values   []*misuseExpression
	Bindings []misuseBinding
}

type misuseBinding struct{ Slot, Value int }

type misuseExpression struct {
	// N creates a channel; h checks channel use; H projects a fresh timer's C.
	Kind       byte // ?: unknown, s: scalar, p: input, v: function, c: call, q: effects, u/o: operators, t: conversion, B: builtin, C: collection, r: range
	Exit       callExit
	Scalar     scalar
	Op         token.Token
	Type       scalarType
	Identity   bool
	Builtin    string
	Collection *collection
	Spread     bool
	Input      int // -1: receiver; -2 and below: captures and local bindings
	Left       *misuseExpression
	Right      *misuseExpression
	Args       []*misuseExpression
	Target     *misuseTarget
	Receiver   *misuseExpression
	Captures   []*misuseExpression
	Reference  bool
	Writable   bool
}

type misuseTarget struct {
	Package      string
	Name         string
	Testing      bool
	Expression   bool // unbound method expression; receiver is the first argument
	Program      *misuseProgram
	TypeArgs     []scalarType
	CaptureTypes bool
	Exit         callExit
}

func newMisuseFactsAnalyzer(enabled func() bool) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: "bubblelint_misuse", Doc: "summarize synctest helper protocols across packages",
		FactTypes: []analysis.Fact{new(misuseFact)}, ResultType: reflect.TypeFor[map[*types.Func]*misuseProgram](),
		Run: func(pass *analysis.Pass) (any, error) {
			imported := make(map[*types.Func]*misuseProgram)
			if !enabled() || migrationStandardLibrarySource(pass) {
				return imported, nil
			}
			c := newChecker(pass, misuseChecks)
			c.collect(true)
			for _, obj := range pass.TypesInfo.Uses {
				fn, ok := obj.(*types.Func)
				if !ok || fn.Pkg() == nil || fn.Pkg() == pass.Pkg {
					continue
				}
				fn = fn.Origin()
				if _, seen := imported[fn]; seen {
					continue
				}
				var fact misuseFact
				if pass.ImportObjectFact != nil && pass.ImportObjectFact(fn, &fact) {
					imported[fn] = fact.Program
				} else {
					imported[fn] = nil
				}
			}
			// Reflection can select promoted methods without a selector use in
			// this package. Keep their imported protocols available to the runner.
			if pass.AllObjectFacts != nil {
				for _, objectFact := range pass.AllObjectFacts() {
					fn, ok := objectFact.Object.(*types.Func)
					fact, relevant := objectFact.Fact.(*misuseFact)
					if ok && relevant {
						imported[fn.Origin()] = fact.Program
					}
				}
			}
			c.misuseFacts = imported
			builder := misuseBuilder{c: c, building: make(map[*ast.BlockStmt]bool)}
			var functions []*types.Func
			for fn := range c.functions {
				if fn != nil && fn.Exported() {
					functions = append(functions, fn)
				}
			}
			sort.Slice(functions, func(i, j int) bool { return functions[i].Pos() < functions[j].Pos() })
			for _, fn := range functions {
				left := misuseSummaryBudget
				program, _ := builder.function(fn, c.functions[fn], nil, &left)
				if program != nil && misuseRelevant(program) {
					pass.ExportObjectFact(fn, &misuseFact{Program: program})
				}
			}
			return imported, nil
		},
	}
}

func (c *checker) misuseTarget(expr ast.Expr) (*misuseTarget, ast.Expr) {
	fn := c.object(expr)
	if fn == nil || fn.Pkg() == nil {
		return nil, nil
	}
	target := &misuseTarget{Package: fn.Pkg().Path(), Name: fn.Name(), Program: c.misuseFacts[fn.Origin()], TypeArgs: c.typeArguments(expr), Exit: functionExit(fn)}
	sig := fn.Type().(*types.Signature)
	target.Testing = sig.Recv() != nil && isTestingOwner(sig.Recv().Type())
	var receiver ast.Expr
	if selector, ok := c.resolve(expr).(*ast.SelectorExpr); ok {
		if selection := c.pass.TypesInfo.Selections[selector]; selection != nil {
			// Cleanup and several other T methods are promoted from the
			// unexported testing.common; ownership belongs to the selected T.
			target.Testing = isTestingOwner(selection.Recv())
			target.Expression = selection.Kind() == types.MethodExpr
			if !target.Expression {
				receiver = selector.X
			}
		}
	}
	return target, receiver
}

type misuseBuilder struct {
	c        *checker
	building map[*ast.BlockStmt]bool
	inputs   map[types.Object]int
	left     *int
	slot     int
}

func (b misuseBuilder) function(fn *types.Func, body function, outer map[types.Object]int, left *int) (*misuseProgram, []*misuseExpression) {
	if b.building[body.body] || *left <= 0 {
		return nil, nil
	}
	b.building[body.body] = true
	defer delete(b.building, body.body)
	b.inputs, b.left, b.slot = make(map[types.Object]int), left, -2
	var captures []*misuseExpression
	var ordered []types.Object
	for obj := range outer {
		if scope := obj.Parent(); scope != nil && scope.Contains(body.body.Pos()) && b.c.captures[body.body][obj] {
			ordered = append(ordered, obj)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Pos() < ordered[j].Pos() })
	for _, obj := range ordered {
		b.inputs[obj] = b.slot
		b.slot--
		captures = append(captures, &misuseExpression{Kind: 'p', Input: outer[obj], Reference: b.c.capturedCells[obj], Writable: b.c.capturedWrites[obj]})
	}
	if fn != nil {
		sig := fn.Type().(*types.Signature)
		if receiver := sig.Recv(); receiver != nil && b.c.trackValue(receiver) {
			b.inputs[receiver] = -1
		}
	}
	index := 0
	if body.params != nil {
		for _, field := range body.params.List {
			for _, name := range field.Names {
				obj := b.c.pass.TypesInfo.Defs[name]
				if b.c.trackValue(obj) {
					b.inputs[obj] = index
				}
				index++
			}
		}
	}
	before := *left
	program := b.graph(body.body)
	for obj, slot := range b.inputs {
		if b.c.capturedCells[obj] {
			program.Cells = append(program.Cells, slot)
		}
	}
	sort.Ints(program.Cells)
	if body.params != nil {
		for _, field := range body.params.List {
			_, program.Variadic = field.Type.(*ast.Ellipsis)
			for _, name := range field.Names {
				program.Params = append(program.Params, collectionKind(b.c.pass.TypesInfo.Defs[name].Type()))
			}
		}
	}
	program.Size = before - *left
	return program, captures
}

func (b *misuseBuilder) graph(body *ast.BlockStmt) *misuseProgram {
	graph, _, predicates := b.c.controlFlow(body)
	program := new(misuseProgram)
	blocks := []*cfg.Block{graph.Blocks[0]}
	indices := map[*cfg.Block]int{blocks[0]: 0}
	for head := 0; head < len(blocks); head++ {
		block := blocks[head]
		*b.left--
		if *b.left < 0 {
			program.Blocks = append(program.Blocks, misuseBlock{Steps: []misuseInstruction{{Kind: 'x'}}})
			continue
		}
		nodes := block.Nodes
		predicate, conditional := predicates[block]
		result := misuseBlock{Steps: b.effects(nodes)}
		if predicate.Kind == 'f' {
			loop := block.Stmt.(*ast.RangeStmt)
			if collectionKind(b.c.pass.TypesInfo.TypeOf(loop.X)) == 'c' {
				operation := &misuseExpression{Kind: 'h', Builtin: "range over channel", Left: b.expressionMode(loop.X, false)}
				result.Steps = append([]misuseInstruction{{Kind: 'e', Expr: operation}}, result.Steps...)
			}
		}
		stopped := len(result.Steps) > 0 && result.Steps[len(result.Steps)-1].Kind == 'x'
		if !stopped {
			if conditional {
				// Nodes evaluate effects once; the edge predicate reads values only.
				result.Condition = b.predicate(predicate)
				if result.Condition == nil || *b.left < 0 {
					result.Steps = append(result.Steps, misuseInstruction{Kind: 'x'})
					stopped = true
				}
			}
		}
		if !stopped {
			result.Exit = block.Return() != nil
			if len(block.Succs) == 0 && len(block.Nodes) > 0 {
				if stmt, ok := block.Nodes[len(block.Nodes)-1].(*ast.ExprStmt); ok {
					if call, ok := ast.Unparen(stmt.X).(*ast.CallExpr); ok {
						_, result.Exit = b.c.flowTermination(call)
					}
				}
			}
			for _, successor := range block.Succs {
				index, exists := indices[successor]
				if !exists {
					index = len(blocks)
					indices[successor] = index
					blocks = append(blocks, successor)
				}
				result.Successors = append(result.Successors, index)
			}
		}
		program.Blocks = append(program.Blocks, result)
	}
	return program
}

func (b *misuseBuilder) effects(nodes []ast.Node) []misuseInstruction {
	var steps []misuseInstruction
	stop := func() []misuseInstruction { return append(steps, misuseInstruction{Kind: 'x'}) }
	for _, node := range nodes {
		*b.left--
		if *b.left < 0 {
			return stop()
		}
		if binding, ok := bindingOf(node); ok {
			step, ok := b.binding(binding)
			if !ok || *b.left < 0 {
				return stop()
			}
			steps = append(steps, step)
			continue
		}
		step := misuseInstruction{Kind: 'e'}
		switch stmt := node.(type) {
		case *ast.ExprStmt:
			step.Expr = b.expression(stmt.X)
		case *ast.ReturnStmt:
			step.Expr = b.sequence(stmt.Results)
		case *ast.GoStmt:
			step.Kind, step.Expr = 'g', b.expression(stmt.Call)
		case *ast.DeferStmt:
			step.Kind, step.Expr = 'd', b.expression(stmt.Call)
		case *ast.SendStmt:
			step.Expr = &misuseExpression{Kind: 'h', Builtin: "send on channel", Left: b.expression(stmt.Chan), Right: b.expression(stmt.Value)}
		case ast.Expr:
			step.Expr = b.expression(stmt)
		default:
			return stop()
		}
		if step.Expr == nil || *b.left < 0 {
			return stop()
		}
		steps = append(steps, step)
	}
	return steps
}

// A value can be unknown while its evaluated children still have known effects.
// Keeping these separate avoids ending a helper at make(chan T, n), indexing or
// arithmetic, without pretending that the resulting value is a known callback.
func (b *misuseBuilder) sequence(expressions []ast.Expr) *misuseExpression {
	result := &misuseExpression{Kind: 'q'}
	for _, expression := range expressions {
		value := b.expression(expression)
		if value == nil {
			return nil
		}
		result.Args = append(result.Args, value)
	}
	return result
}

func (b *misuseBuilder) binding(binding valueBinding) (misuseInstruction, bool) {
	step := misuseInstruction{Kind: 'a'}
	// LHS indexing/dereference effects precede the RHS evaluations.
	for _, lhs := range binding.Left {
		if _, simple := ast.Unparen(lhs).(*ast.Ident); !simple {
			value := b.expression(lhs)
			if value == nil {
				return step, false
			}
			step.Values = append(step.Values, value)
		}
	}
	base := len(step.Values)
	if binding.Zero {
		for _, lhs := range binding.Left {
			value := zeroArgument(b.c.pass.TypesInfo.TypeOf(lhs), b.c.pass.TypesSizes)
			step.Values = append(step.Values, &misuseExpression{Kind: 's', Scalar: value.scalar, Collection: value.collection})
		}
	} else {
		for _, rhs := range binding.Right {
			value := b.expression(rhs)
			if value == nil {
				return step, false
			}
			step.Values = append(step.Values, value)
		}
	}
	if binding.Op != token.ILLEGAL {
		left := b.expression(binding.Left[0])
		if left == nil {
			return step, false
		}
		step.Values[base] = &misuseExpression{Kind: 'o', Op: binding.Op, Type: scalarTypeOf(b.c.pass.TypesInfo.TypeOf(binding.Left[0]), b.c.pass.TypesSizes), Left: left, Right: step.Values[base]}
	}
	for i, lhs := range binding.Left {
		id, ok := ast.Unparen(lhs).(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		obj := b.c.pass.TypesInfo.ObjectOf(id)
		if !b.c.trackValue(obj) {
			continue
		}
		slot, exists := b.inputs[obj]
		if !exists {
			slot = b.slot
			b.slot--
			b.inputs[obj] = slot
		}
		value := -1
		if binding.Zero || len(binding.Left) == len(binding.Right) {
			value = base + i
		}
		step.Bindings = append(step.Bindings, misuseBinding{slot, value})
	}
	return step, true
}

func (b *misuseBuilder) expression(expr ast.Expr) *misuseExpression {
	return b.expressionMode(expr, true)
}

func (b *misuseBuilder) expressionMode(expr ast.Expr, effects bool) *misuseExpression {
	*b.left--
	if *b.left < 0 {
		return nil
	}
	expr = ast.Unparen(expr)
	if b.c.pass.TypesInfo.Types[expr].IsNil() {
		return &misuseExpression{Kind: 's', Collection: &collection{Kind: 'n', Nil: true, Length: integerScalar(0), Capacity: integerScalar(0)}}
	}
	if b.c.pass.TypesInfo.Types[expr].IsType() {
		return &misuseExpression{Kind: '?'}
	}
	if id, ok := expr.(*ast.Ident); ok {
		if index, known := b.inputs[b.c.pass.TypesInfo.ObjectOf(id)]; known {
			return &misuseExpression{Kind: 'p', Input: index}
		}
	}
	expr = b.c.resolveValue(expr)
	if id, ok := expr.(*ast.Ident); ok {
		if index, known := b.inputs[b.c.pass.TypesInfo.ObjectOf(id)]; known {
			return &misuseExpression{Kind: 'p', Input: index}
		}
	}
	typ := scalarTypeOf(b.c.pass.TypesInfo.TypeOf(expr), b.c.pass.TypesSizes)
	if value := b.c.pass.TypesInfo.Types[expr].Value; value != nil {
		return &misuseExpression{Kind: 's', Scalar: scalarOf(value), Type: typ}
	}
	if b.c.unevaluated(expr) {
		return &misuseExpression{Kind: '?'}
	}
	if effects {
		if id, ok := expr.(*ast.Ident); ok {
			if builtin, ok := b.c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "close" {
				return &misuseExpression{Kind: 'v', Target: &misuseTarget{Package: "builtin", Name: "close"}}
			}
		}
		if target, receiver := b.c.misuseTarget(expr); target != nil {
			if local, ok := b.c.functions[b.c.object(expr).Origin()]; ok {
				target.Program, _ = b.function(b.c.object(expr), local, nil, b.left)
			} else if target.Program != nil {
				*b.left -= target.Program.Size
			}
			result := &misuseExpression{Kind: 'v', Target: target}
			if receiver != nil {
				result.Receiver = b.expression(receiver)
				if result.Receiver == nil {
					return nil
				}
			}
			return result
		}
	}
	child := func(value ast.Expr) *misuseExpression { return b.expressionMode(value, effects) }
	switch expr := expr.(type) {
	case *ast.BadExpr:
		return &misuseExpression{Kind: '?'}
	case *ast.BasicLit:
		return &misuseExpression{Kind: 's', Scalar: scalarOf(constant.MakeFromLiteral(expr.Value, expr.Kind, 0))}
	case *ast.CallExpr:
		if len(expr.Args) == 1 && b.c.pass.TypesInfo.Types[expr.Fun].IsType() {
			identity := valueIdentityConversion(b.c.pass.TypesInfo.TypeOf(expr))
			value := child(expr.Args[0])
			if value == nil {
				return nil
			}
			return &misuseExpression{Kind: 't', Left: value, Type: typ, Identity: identity}
		}
		if id, ok := ast.Unparen(expr.Fun).(*ast.Ident); ok {
			if builtin, ok := b.c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "recover" {
				if effects {
					return &misuseExpression{Kind: 'R'}
				}
				return &misuseExpression{Kind: '?'}
			}
			if builtin, ok := b.c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "make" && collectionKind(b.c.pass.TypesInfo.TypeOf(expr)) == 'c' {
				result := &misuseExpression{Kind: 'N'}
				for _, arg := range expr.Args[1:] {
					result.Args = append(result.Args, child(arg))
				}
				return result
			}
			if builtin, ok := b.c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && builtin.Name() == "make" && collectionKind(b.c.pass.TypesInfo.TypeOf(expr)) == 's' && len(expr.Args) >= 2 {
				values := make([]*misuseExpression, len(expr.Args)-1)
				for i, arg := range expr.Args[1:] {
					values[i] = child(arg)
					if values[i] == nil {
						return nil
					}
				}
				return &misuseExpression{Kind: 'C', Builtin: "make", Args: values}
			}
			if builtin, ok := b.c.pass.TypesInfo.ObjectOf(id).(*types.Builtin); ok && scalarBuiltinName(builtin.Name()) {
				values := make([]*misuseExpression, len(expr.Args))
				for i, arg := range expr.Args {
					values[i] = child(arg)
					if values[i] == nil {
						return nil
					}
				}
				if len(expr.Args) == 1 && (builtin.Name() == "len" || builtin.Name() == "cap") {
					if length, known := arrayRangeSize(b.c.pass.TypesInfo.TypeOf(expr.Args[0])); known {
						return &misuseExpression{Kind: 'k', Left: values[0], Scalar: scalarOf(constant.MakeInt64(length))}
					}
				}
				return &misuseExpression{Kind: 'B', Builtin: builtin.Name(), Args: values, Type: typ}
			}
		}

		if !effects {
			return &misuseExpression{Kind: '?'}
		}
		result := &misuseExpression{Kind: 'c', Left: b.expression(expr.Fun), Spread: expr.Ellipsis.IsValid()}
		result.Exit = b.c.callExit(expr)
		if result.Left == nil {
			return nil
		}
		for _, arg := range expr.Args {
			value := b.expression(arg)
			if value == nil {
				return nil
			}
			result.Args = append(result.Args, value)
		}
		return result
	case *ast.FuncLit:
		if !effects {
			return &misuseExpression{Kind: '?'}
		}
		program, captures := b.function(nil, function{expr.Body, expr.Type.Params}, b.inputs, b.left)
		if program == nil {
			return nil
		}
		return &misuseExpression{Kind: 'v', Target: &misuseTarget{Program: program, CaptureTypes: true}, Captures: captures}
	case *ast.UnaryExpr:
		if expr.Op == token.ARROW && effects {
			return &misuseExpression{Kind: 'h', Builtin: "receive from channel", Left: child(expr.X)}
		}
		if expr.Op == token.NOT || expr.Op == token.ADD || expr.Op == token.SUB || expr.Op == token.XOR {
			value := child(expr.X)
			if value == nil {
				return nil
			}
			return &misuseExpression{Kind: 'u', Op: expr.Op, Type: typ, Left: value}
		}
		if effects {
			return b.sequence([]ast.Expr{expr.X})
		}
	case *ast.BinaryExpr:
		left, right := child(expr.X), child(expr.Y)
		if left == nil || right == nil {
			return nil
		}
		return &misuseExpression{Kind: 'o', Op: expr.Op, Type: typ, Left: left, Right: right}
	case *ast.IndexExpr:
		if effects {
			return b.sequence([]ast.Expr{expr.X, expr.Index})
		}
	case *ast.SliceExpr:
		if effects {
			values := []ast.Expr{expr.X}
			for _, index := range []ast.Expr{expr.Low, expr.High, expr.Max} {
				if index != nil {
					values = append(values, index)
				}
			}
			return b.sequence(values)
		}
	case *ast.StarExpr:
		if effects {
			return b.sequence([]ast.Expr{expr.X})
		}
	case *ast.SelectorExpr:
		if expr.Sel.Name == "C" {
			if b.c.freshTimerChannel(expr.X) {
				return &misuseExpression{Kind: 'H', Left: child(expr.X)}
			}
		}
		if effects {
			return b.sequence([]ast.Expr{expr.X})
		}
	case *ast.CompositeLit:
		if value, known := b.c.collectionValue(expr, state{}); known {
			result := &misuseExpression{Kind: 's', Collection: value.collection}
			if effects {
				result.Kind = 'C'
				result.Builtin = "literal"
				for _, element := range expr.Elts {
					arg := b.expression(element)
					if arg == nil {
						return nil
					}
					result.Args = append(result.Args, arg)
				}
			}
			return result
		}
		if effects {
			return b.sequence(expr.Elts)
		}
	case *ast.KeyValueExpr:
		if effects {
			return b.sequence([]ast.Expr{expr.Key, expr.Value})
		}
	}
	if !effects {
		return &misuseExpression{Kind: '?'}
	}
	if _, ok := expr.(*ast.Ident); ok {
		return &misuseExpression{Kind: '?'}
	}
	return nil
}

func misuseRelevant(program *misuseProgram) bool {
	var expression func(*misuseExpression) bool
	expression = func(expr *misuseExpression) bool {
		if expr == nil {
			return false
		}
		if expr.Exit != 0 || expr.Kind == 'R' || expr.Kind == 'N' || expr.Kind == 'h' || expr.Kind == 'H' {
			return true
		}
		if expr.Kind == 'c' && expr.Left != nil && expr.Left.Kind == 'p' {
			return true
		}
		if target := expr.Target; target != nil {
			resource := target.Package == "builtin" && target.Name == "close" ||
				target.Package == "time" && (resourceKind(target.Package, target.Name) != 0 || target.Name == "Stop" || target.Name == "Reset")
			if resource || target.Exit != 0 || target.Package == "testing/synctest" || target.Testing || target.Program != nil && misuseRelevant(target.Program) {
				return true
			}
		}
		if expression(expr.Left) || expression(expr.Right) || expression(expr.Receiver) {
			return true
		}
		for _, arg := range append(append([]*misuseExpression{}, expr.Args...), expr.Captures...) {
			if expression(arg) {
				return true
			}
		}
		return false
	}
	for _, block := range program.Blocks {
		if expression(block.Condition) {
			return true
		}
		for _, step := range block.Steps {
			if expression(step.Expr) {
				return true
			}
			for _, value := range step.Values {
				if expression(value) {
					return true
				}
			}
		}
	}
	return false
}

func (b *misuseBuilder) predicate(predicate flowPredicate) *misuseExpression {
	if predicate.Kind == 'b' {
		return b.expressionMode(predicate.Left, false)
	}
	left := &misuseExpression{Kind: 's', Scalar: scalarOf(constant.MakeBool(true))}
	if predicate.Left != nil {
		left = b.expressionMode(predicate.Left, false)
	}
	if predicate.Kind == 'f' || predicate.Kind == 'n' {
		if length, known := arrayRangeSize(b.c.pass.TypesInfo.TypeOf(predicate.Left)); known {
			left = &misuseExpression{Kind: 's', Scalar: scalarOf(constant.MakeInt64(length))}
		}
		if left == nil {
			return nil
		}
		op := token.GTR
		if predicate.Kind == 'n' {
			op = token.LEQ
		}
		return &misuseExpression{Kind: 'r', Left: left, Op: op}
	}
	right := b.expressionMode(predicate.Right, false)
	if left == nil || right == nil {
		return nil
	}
	return &misuseExpression{Kind: 'o', Op: token.EQL, Type: scalarType{Kind: types.Bool}, Left: left, Right: right}
}
