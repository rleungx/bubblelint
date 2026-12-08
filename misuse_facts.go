package bubblelint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"reflect"
	"sort"

	"golang.org/x/tools/go/analysis"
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
	Steps []misuseInstruction
	Size  int
}

type misuseInstruction struct {
	Kind byte // e: expression, i: if, r: return, a: immutable binding, d: defer, g: go, x: unknown continuation
	Slot int
	Expr *misuseExpression
	Then []misuseInstruction
	Else []misuseInstruction
}

type misuseExpression struct {
	Kind     byte // ?: unknown, b: bool, p: input, v: function, c: call, !/&/|/=/~: bool operations
	Boolean  byte
	Input    int // -1: receiver; -2 and below: captures and local bindings
	Left     *misuseExpression
	Right    *misuseExpression
	Args     []*misuseExpression
	Target   *misuseTarget
	Receiver *misuseExpression
	Captures []*misuseExpression
}

type misuseTarget struct {
	Package    string
	Name       string
	Testing    bool
	Expression bool // unbound method expression; receiver is the first argument
	Program    *misuseProgram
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
				if program != nil && misuseRelevant(program.Steps) {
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
	target := &misuseTarget{Package: fn.Pkg().Path(), Name: fn.Name(), Program: c.misuseFacts[fn.Origin()]}
	sig := fn.Type().(*types.Signature)
	target.Testing = sig.Recv() != nil && isTestingT(sig.Recv().Type())
	var receiver ast.Expr
	if selector, ok := c.resolve(expr).(*ast.SelectorExpr); ok {
		if selection := c.pass.TypesInfo.Selections[selector]; selection != nil {
			// Cleanup and several other T methods are promoted from the
			// unexported testing.common; ownership belongs to the selected T.
			target.Testing = isTestingT(selection.Recv())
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
		if scope := obj.Parent(); scope != nil && scope.Contains(body.body.Pos()) {
			ordered = append(ordered, obj)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Pos() < ordered[j].Pos() })
	for _, obj := range ordered {
		b.inputs[obj] = b.slot
		b.slot--
		captures = append(captures, &misuseExpression{Kind: 'p', Input: outer[obj]})
	}
	if fn != nil {
		sig := fn.Type().(*types.Signature)
		if receiver := sig.Recv(); receiver != nil && !b.c.assigned[receiver] {
			b.inputs[receiver] = -1
		}
	}
	index := 0
	if body.params != nil {
		for _, field := range body.params.List {
			for _, name := range field.Names {
				obj := b.c.pass.TypesInfo.Defs[name]
				if !b.c.assigned[obj] {
					b.inputs[obj] = index
				}
				index++
			}
		}
	}
	before := *left
	steps := b.statements(body.body.List)
	return &misuseProgram{Steps: steps, Size: before - *left}, captures
}

func (b *misuseBuilder) statements(statements []ast.Stmt) []misuseInstruction {
	var steps []misuseInstruction
	// An unsupported tail does not invalidate effects already reached. Stop
	// this path explicitly: skipping the tail could invent calls after a loop
	// or run defers even when the helper never returns.
	stop := func() []misuseInstruction {
		return append(steps, misuseInstruction{Kind: 'x'})
	}
	for _, statement := range statements {
		*b.left--
		if *b.left < 0 {
			return stop()
		}
		var step misuseInstruction
		switch stmt := statement.(type) {
		case *ast.EmptyStmt:
			continue
		case *ast.BlockStmt:
			nested := b.statements(stmt.List)
			steps = append(steps, nested...)
			continue
		case *ast.ExprStmt:
			step.Kind, step.Expr = 'e', b.expression(stmt.X)
		case *ast.ReturnStmt:
			step.Kind = 'r'
			if len(stmt.Results) > 1 {
				return stop()
			}
			if len(stmt.Results) == 1 {
				step.Expr = b.expression(stmt.Results[0])
			}
		case *ast.GoStmt:
			step.Kind, step.Expr = 'g', b.expression(stmt.Call)
		case *ast.DeferStmt:
			step.Kind, step.Expr = 'd', b.expression(stmt.Call)
		case *ast.AssignStmt:
			if len(stmt.Lhs) != 1 || len(stmt.Rhs) != 1 {
				return stop()
			}
			var ok bool
			step, ok = b.binding(stmt.Lhs[0], stmt.Rhs[0])
			if !ok {
				return stop()
			}
		case *ast.DeclStmt:
			decl, ok := stmt.Decl.(*ast.GenDecl)
			if !ok || decl.Tok != token.VAR || len(decl.Specs) != 1 {
				return stop()
			}
			spec := decl.Specs[0].(*ast.ValueSpec)
			if len(spec.Names) != 1 || len(spec.Values) > 1 {
				return stop()
			}
			if len(spec.Values) == 0 {
				// A zero-value declaration has no initializer effects. Keep an
				// immutable bool's false value; other or mutated values stay unknown.
				id := spec.Names[0]
				obj := b.c.pass.TypesInfo.Defs[id]
				if b.c.assignments[obj] != 1 || id.Name == "_" {
					continue
				}
				step.Kind, step.Slot = 'a', b.slot
				step.Expr = &misuseExpression{Kind: '?'}
				if basic, ok := obj.Type().Underlying().(*types.Basic); ok && basic.Info()&types.IsBoolean != 0 {
					step.Expr.Kind, step.Expr.Boolean = 'b', 1
				}
				b.inputs[obj] = b.slot
				b.slot--
				break
			}
			step, ok = b.binding(spec.Names[0], spec.Values[0])
			if !ok {
				return stop()
			}
		case *ast.IfStmt:
			if stmt.Init != nil {
				initial := b.statements([]ast.Stmt{stmt.Init})
				steps = append(steps, initial...)
			}
			step.Kind, step.Expr = 'i', b.expression(stmt.Cond)
			step.Then = b.statements(stmt.Body.List)
			if stmt.Else != nil {
				step.Else = b.statements([]ast.Stmt{stmt.Else})
			}
		default:
			return stop()
		}
		if step.Expr == nil && step.Kind != 'r' || *b.left < 0 {
			return stop()
		}
		steps = append(steps, step)
	}
	return steps
}

func (b *misuseBuilder) binding(lhs, rhs ast.Expr) (misuseInstruction, bool) {
	step := misuseInstruction{Kind: 'a', Expr: b.expression(rhs)}
	id, ok := lhs.(*ast.Ident)
	if !ok || step.Expr == nil {
		return step, false
	}
	if id.Name == "_" {
		step.Kind = 'e'
		return step, true
	}
	obj := b.c.pass.TypesInfo.ObjectOf(id)
	if b.c.assignments[obj] != 1 {
		return step, false
	}
	step.Slot, b.inputs[obj] = b.slot, b.slot
	b.slot--
	return step, true
}

func (b *misuseBuilder) expression(expr ast.Expr) *misuseExpression {
	*b.left--
	if *b.left < 0 {
		return nil
	}
	expr = ast.Unparen(expr)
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
	if value := b.c.pass.TypesInfo.Types[expr].Value; value != nil && value.Kind() == constant.Bool {
		boolean := byte(1)
		if constant.BoolVal(value) {
			boolean = 2
		}
		return &misuseExpression{Kind: 'b', Boolean: boolean}
	}
	switch expr := expr.(type) {
	case *ast.CallExpr:
		if stops, _ := b.c.flowTermination(expr); stops {
			return nil
		}
		result := &misuseExpression{Kind: 'c', Left: b.expression(expr.Fun)}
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
		program, captures := b.function(nil, function{expr.Body, expr.Type.Params}, b.inputs, b.left)
		if program == nil {
			return nil
		}
		return &misuseExpression{Kind: 'v', Target: &misuseTarget{Program: program}, Captures: captures}
	case *ast.UnaryExpr:
		if expr.Op == token.NOT {
			left := b.expression(expr.X)
			if left == nil {
				return nil
			}
			return &misuseExpression{Kind: '!', Left: left}
		}
	case *ast.BinaryExpr:
		kind := map[token.Token]byte{token.LAND: '&', token.LOR: '|', token.EQL: '=', token.NEQ: '~'}[expr.Op]
		if kind != 0 {
			left, right := b.expression(expr.X), b.expression(expr.Y)
			if left == nil || right == nil {
				return nil
			}
			return &misuseExpression{Kind: kind, Left: left, Right: right}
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
	// Unsupported value expressions may contain calls. Refuse the protocol
	// rather than silently omitting their execution or inventing a target.
	if _, ok := expr.(*ast.Ident); ok {
		return &misuseExpression{Kind: '?'}
	}
	if _, ok := expr.(*ast.BasicLit); ok {
		return &misuseExpression{Kind: '?'}
	}
	return nil
}

func misuseRelevant(steps []misuseInstruction) bool {
	var expression func(*misuseExpression) bool
	expression = func(expr *misuseExpression) bool {
		if expr == nil {
			return false
		}
		if expr.Kind == 'c' && expr.Left != nil && expr.Left.Kind == 'p' {
			return true
		}
		if target := expr.Target; target != nil && (target.Package == "testing/synctest" || target.Testing || target.Program != nil && misuseRelevant(target.Program.Steps)) {
			return true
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
	for _, step := range steps {
		if expression(step.Expr) || misuseRelevant(step.Then) || misuseRelevant(step.Else) {
			return true
		}
	}
	return false
}
