// Package bubblelint checks testing/synctest usage and suggests tests to migrate.
package bubblelint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"go/version"
	"maps"
	"strings"
	"unicode"

	"golang.org/x/tools/go/analysis"
)

// New returns an independent analyzer. Nil enables misuse checks. Invalid Options
// are reported when the analyzer runs; use Options.Validate to check them early.
func New(options *Options) *analysis.Analyzer {
	selection := newCheckSelection(options)
	explain := options != nil && options.ExplainMigration
	effects := newMigrationEffectsAnalyzer(func() bool {
		return selection.enabled&(migrationChecks|checkST102) != 0 || explain
	})
	misuse := newMisuseFactsAnalyzer(func() bool { return selection.enabled&misuseChecks != 0 })
	a := &analysis.Analyzer{
		Name:     "bubblelint",
		Doc:      "check testing/synctest usage and find timeout-based concurrent tests",
		Requires: []*analysis.Analyzer{effects, misuse},
	}
	a.Flags.Var(selection, "checks", "comma-separated checks: all, ST001, ST002, ST003, ST100, ST101, ST102; prefix a name with '-' to disable it")
	a.Flags.BoolVar(&explain, "explain-migration", explain, "explain blocked and unproven migration candidates; does not offer fixes")
	a.Run = func(pass *analysis.Pass) (any, error) {
		if selection.err != nil {
			return nil, selection.err
		}
		if selection.enabled != 0 || explain {
			c := newChecker(pass, selection.enabled)
			c.explainMigration = explain
			c.effects, _ = pass.ResultOf[effects].(*migrationEffectsResult)
			c.misuseFacts, _ = pass.ResultOf[misuse].(map[*types.Func]*misuseProgram)
			c.run()
		}
		return nil, nil
	}
	return a
}

type function struct {
	body   *ast.BlockStmt
	params *ast.FieldList
}

type functionResult struct {
	call  *ast.CallExpr
	index int
}

// testContext separates the T's cleanup execution context from the restrictions
// on the special T supplied by synctest.Test. A missing binding is unknown.
type testContext struct {
	bubble   bool
	synctest bool
	suite    types.Type
}

type state struct {
	bubble            bool
	background        bool
	async             bool
	suppressSleep     bool
	suppressMigration bool
	tests             map[types.Object]testContext
	values            map[types.Object]argumentValue
}

type visitKey struct {
	body              *ast.BlockStmt
	bubble            bool
	background        bool
	async             bool
	suppressSleep     bool
	suppressMigration bool
	bindings          string
}

type checker struct {
	pass            *analysis.Pass
	checks          checkSet
	functions       map[*types.Func]function
	aliases         map[types.Object]ast.Expr
	functionResults map[types.Object]functionResult
	assigned        map[types.Object]bool
	assignments     map[types.Object]int
	timeouts        map[*ast.CallExpr]bool
	visited         map[visitKey]bool
	reported        map[token.Pos]map[string]bool
	roots           []function
	suiteTMutable   bool
	suiteEntries    map[*ast.BlockStmt]bool
	misuseFacts     map[*types.Func]*misuseProgram

	parallelFixes      map[*ast.CallExpr][]analysis.SuggestedFix
	migrationFixes     map[*ast.CallExpr][]analysis.SuggestedFix
	migrationBarriers  map[*ast.BlockStmt]bool
	reviewBarriers     map[*ast.BlockStmt]bool
	effects            *migrationEffectsResult
	explainMigration   bool
	effectConditional  bool
	coarseEffects      *migrationEffectsResult
	programs           map[*ast.BlockStmt]*migrationProgram
	programBuilding    map[*ast.BlockStmt]bool
	objectReferences   map[ast.Expr]int
	migrationTypes     *migrationTypeResolver
	migrationFactOwner bool
	contextProofs      map[*ast.BlockStmt][]migrationSSAProof
	contextNotes       map[*ast.BlockStmt][]analysis.RelatedInformation
	reviewScopes       map[*ast.BlockStmt]*migrationReviewScope
}

func newChecker(pass *analysis.Pass, checks checkSet) *checker {
	return &checker{
		pass: pass, checks: checks,
		migrationTypes:  &migrationTypeResolver{root: pass.Pkg},
		functions:       make(map[*types.Func]function),
		aliases:         make(map[types.Object]ast.Expr),
		functionResults: make(map[types.Object]functionResult),
		assigned:        make(map[types.Object]bool),
		timeouts:        make(map[*ast.CallExpr]bool),
		visited:         make(map[visitKey]bool),
		reported:        make(map[token.Pos]map[string]bool),
	}
}

func (c *checker) collect(includeProduction bool) {
	for _, file := range c.pass.Files {
		if ast.IsGenerated(file) && !includeProduction {
			continue
		}
		for _, decl := range file.Decls {
			if n, ok := decl.(*ast.FuncDecl); ok && n.Body != nil {
				obj, _ := c.pass.TypesInfo.Defs[n.Name].(*types.Func)
				fn := function{n.Body, n.Type.Params}
				c.functions[obj] = fn
				if !ast.IsGenerated(file) && c.isTest(n, file) {
					c.roots = append(c.roots, fn)
				}
			}
		}
	}
	// Misuse checks start at tests; migration summaries also inspect production.
	if len(c.roots) == 0 && !includeProduction {
		return
	}
	// A function value or T alias is followed only if it has one assignment.
	writes := make(map[types.Object]int)
	entryBindings := make(map[types.Object]bool)
	recordEntry := func(fields *ast.FieldList) {
		if fields == nil {
			return
		}
		for _, field := range fields.List {
			for _, name := range field.Names {
				if obj := c.pass.TypesInfo.Defs[name]; obj != nil {
					writes[obj]++
					entryBindings[obj] = true
				}
			}
		}
	}
	for _, file := range c.pass.Files {
		if ast.IsGenerated(file) && !includeProduction {
			continue
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.SelectorExpr:
				// Explicit SetT calls can change ownership through aliases or
				// helpers. Do not infer suite.T cleanup ownership in that case.
				method, _ := c.pass.TypesInfo.ObjectOf(n.Sel).(*types.Func)
				c.suiteTMutable = c.suiteTMutable || testifySuiteMethod(method, "SetT")
			case *ast.FuncDecl:
				recordEntry(n.Recv)
			case *ast.FuncType:
				// Parameters and named results already have a value on entry.
				recordEntry(n.Params)
				recordEntry(n.Results)
			case *ast.AssignStmt:
				for i, lhs := range n.Lhs {
					if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
						obj := c.pass.TypesInfo.ObjectOf(id)
						writes[obj]++
						if len(n.Lhs) == len(n.Rhs) {
							c.aliases[obj] = n.Rhs[i]
						} else if len(n.Rhs) == 1 && c.functionValue(lhs) {
							if call, ok := ast.Unparen(n.Rhs[0]).(*ast.CallExpr); ok {
								c.functionResults[obj] = functionResult{call, i}
							}
						}
					}
				}
			case *ast.RangeStmt:
				for _, lhs := range []ast.Expr{n.Key, n.Value} {
					if id, ok := ast.Unparen(lhs).(*ast.Ident); ok {
						writes[c.pass.TypesInfo.ObjectOf(id)]++
					}
				}
			case *ast.ValueSpec:
				for i, id := range n.Names {
					obj := c.pass.TypesInfo.Defs[id]
					writes[obj]++
					if len(n.Names) == len(n.Values) {
						c.aliases[obj] = n.Values[i]
					} else if len(n.Values) == 1 && c.functionValue(id) {
						if call, ok := ast.Unparen(n.Values[0]).(*ast.CallExpr); ok {
							c.functionResults[obj] = functionResult{call, i}
						}
					}
				}
			case *ast.IncDecStmt:
				if id, ok := ast.Unparen(n.X).(*ast.Ident); ok {
					writes[c.pass.TypesInfo.ObjectOf(id)]++
				}
			case *ast.UnaryExpr:
				if id, ok := ast.Unparen(n.X).(*ast.Ident); ok && n.Op == token.AND {
					writes[c.pass.TypesInfo.ObjectOf(id)] += 2
				}
			}
			return true
		})
	}
	for obj := range c.aliases {
		if obj == nil || writes[obj] != 1 {
			delete(c.aliases, obj)
		}
	}
	c.assignments = writes
	for obj, count := range writes {
		if count != 1 {
			delete(c.functionResults, obj)
		}
		c.assigned[obj] = count > 0
		if entryBindings[obj] {
			c.assigned[obj] = count > 1
		}
	}
}

func (c *checker) run() {
	c.collect(false)
	if len(c.roots) == 0 {
		return
	}
	if c.checks&checkST003 != 0 {
		c.findParallelFixes()
	}
	if c.effects != nil {
		c.migrationBarriers = c.effects.barriers
		c.reviewBarriers = c.effects.reviewBarriers
		c.refineMigrationContexts()
	}
	if c.checks&migrationChecks != 0 {
		c.findMigrationFixes()
	}
	for _, root := range c.roots {
		c.invoke(root, state{}, nil, &testContext{})
	}
}

func (c *checker) isTest(fn *ast.FuncDecl, file *ast.File) bool {
	if fn.Recv != nil || !strings.HasSuffix(c.pass.Fset.Position(file.Pos()).Filename, "_test.go") ||
		!strings.HasPrefix(fn.Name.Name, "Test") {
		return false
	}
	suffix := strings.TrimPrefix(fn.Name.Name, "Test")
	if suffix != "" {
		for _, r := range suffix {
			if unicode.IsLower(r) {
				return false
			}
			break
		}
	}
	obj, _ := c.pass.TypesInfo.Defs[fn.Name].(*types.Func)
	if obj == nil {
		return false
	}
	sig := obj.Type().(*types.Signature)
	return !sig.Variadic() && sig.Params().Len() == 1 && sig.Results().Len() == 0 && isTestingT(sig.Params().At(0).Type())
}

func isTestingT(t types.Type) bool {
	pointer, ok := types.Unalias(t).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(pointer.Elem()).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "testing" && named.Obj().Name() == "T"
}

func (c *checker) resolve(expr ast.Expr) ast.Expr {
	seen := make(map[types.Object]bool)
	for {
		expr = ast.Unparen(expr)
		id, ok := expr.(*ast.Ident)
		if !ok {
			return expr
		}
		obj := c.pass.TypesInfo.ObjectOf(id)
		next := c.aliases[obj]
		if next == nil || seen[obj] {
			return expr
		}
		seen[obj] = true
		expr = next
	}
}

func (c *checker) object(expr ast.Expr) *types.Func {
	expr = c.resolve(expr)
	switch x := expr.(type) {
	case *ast.Ident:
		fn, _ := c.pass.TypesInfo.ObjectOf(x).(*types.Func)
		return fn
	case *ast.SelectorExpr:
		fn, _ := c.pass.TypesInfo.ObjectOf(x.Sel).(*types.Func)
		return fn
	case *ast.IndexExpr:
		return c.object(x.X)
	case *ast.IndexListExpr:
		return c.object(x.X)
	}
	return nil
}

func (c *checker) named(expr ast.Expr, path, name string) bool {
	fn := c.object(expr)
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == path && fn.Name() == name
}

func (c *checker) callable(expr ast.Expr) (function, bool) {
	if literal, ok := c.resolve(expr).(*ast.FuncLit); ok {
		return function{literal.Body, literal.Type.Params}, true
	}
	obj := c.object(expr)
	if obj != nil {
		fn, ok := c.functions[obj.Origin()]
		return fn, ok
	}
	return function{}, false
}

// callback follows a known callback body or checks a standard-library function
// value whose body is outside this package. Diagnostics belong to the callback
// expression at this registration site, including when it is an alias.
func (c *checker) callback(expr ast.Expr, s state, callbackT *testContext) {
	if value, known := c.boundArgument(expr, s); known {
		c.invokeArgument(value, s, nil, callbackT, expr)
		return
	}
	if fn, ok := c.callable(expr); ok {
		c.invoke(fn, s, nil, callbackT)
		return
	}
	if c.checks&misuseChecks == 0 {
		return
	}
	c.checkBubbleOnly(expr, expr, s)
	if target, receiver := c.misuseTarget(expr); target != nil && target.Program != nil {
		closure := &misuseClosure{target: target}
		if receiver != nil {
			closure.receiver = c.argument(receiver, s)
		}
		c.invokeMisuse(closure, s, nil, callbackT, expr)
	}
	selector, ok := c.resolve(expr).(*ast.SelectorExpr)
	if !ok {
		return
	}
	selection := c.pass.TypesInfo.Selections[selector]
	if selection == nil || !isTestingT(selection.Recv()) || !c.named(expr, "testing", "Parallel") {
		return
	}
	context, known := c.testContext(selector.X, s)
	if selection.Kind() == types.MethodExpr {
		known = callbackT != nil
		if known {
			context = *callbackT
		}
	}
	if known && context.synctest {
		c.report(expr, "ST003", "testing.T.Parallel must not be called on the *testing.T provided by synctest.Test")
	}
}

func (c *checker) checkBubbleOnly(expr ast.Expr, site ast.Node, s state) {
	if c.checks&checkST001 == 0 || s.bubble {
		return
	}
	fn := c.object(expr)
	if fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == "testing/synctest" && (fn.Name() == "Wait" || fn.Name() == "Sleep") {
		c.report(site, "ST001", "synctest."+fn.Name()+" is called outside a synctest bubble on this test call path")
	}
}

// methodCall gives method values and method expressions the same receiver and
// argument layout, including calls through immutable aliases.
func (c *checker) methodCall(call *ast.CallExpr) (*types.Func, ast.Expr, []ast.Expr) {
	selector, ok := c.resolve(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil, nil, nil
	}
	selection := c.pass.TypesInfo.Selections[selector]
	if selection == nil {
		return nil, nil, nil
	}
	receiver, args := selector.X, call.Args
	if selection.Kind() == types.MethodExpr {
		if len(args) == 0 {
			return nil, nil, nil
		}
		receiver, args = args[0], args[1:]
	}
	fn, _ := selection.Obj().(*types.Func)
	return fn, receiver, args
}

func (c *checker) testContext(expr ast.Expr, s state) (testContext, bool) {
	if call, ok := c.resolve(expr).(*ast.CallExpr); ok {
		if method, receiver, args := c.methodCall(call); !c.suiteTMutable && testifySuiteMethod(method, "T") && len(args) == 0 {
			return c.testContext(receiver, s)
		}
	}
	if id, ok := ast.Unparen(expr).(*ast.Ident); ok {
		if context, known := s.tests[c.pass.TypesInfo.ObjectOf(id)]; known {
			return context, true
		}
	}
	if id, ok := c.resolve(expr).(*ast.Ident); ok {
		context, known := s.tests[c.pass.TypesInfo.ObjectOf(id)]
		return context, known
	}
	return testContext{}, false
}

func (c *checker) invoke(fn function, s state, args []ast.Expr, callbackT *testContext) bool {
	return c.invokeValues(fn, s, c.arguments(args, s), callbackT)
}

func (c *checker) invokeValues(fn function, s state, args []argumentValue, callbackT *testContext) bool {
	reviewCaller := !s.suppressMigration
	if c.checks&(migrationChecks|checkST102) != 0 && !s.bubble && !s.suppressMigration {
		s.suppressMigration = c.migrationBarriers[fn.body]
	}
	bindings, values := capturedArguments(s, fn.body.Pos())
	index := 0
	if fn.params != nil {
		for _, field := range fn.params.List {
			for _, name := range field.Names {
				var value argumentValue
				if callbackT != nil && index == 0 {
					value.test = callbackT
				} else if index < len(args) {
					value = args[index]
				}
				obj := c.pass.TypesInfo.Defs[name]
				delete(bindings, obj)
				delete(values, obj)
				if obj != nil && !c.assigned[obj] {
					if value.test != nil {
						bindings[obj] = *value.test
					} else if value.boolean != 0 || value.local != nil || value.remote != nil {
						values[obj] = value
					}
				}
				index++
			}
		}
	}
	s.tests, s.values = bindings, values
	key := visitKey{fn.body, s.bubble, s.background, s.async, s.suppressSleep, s.suppressMigration, argumentBindingsKey(bindings, values)}
	if result, seen := c.visited[key]; seen {
		return result
	}
	// Seed the result before descending so recursive helpers terminate.
	c.visited[key] = s.async
	if c.checks&checkST102 != 0 && !s.bubble && !s.background && reviewCaller && len(s.tests) != 0 &&
		(!s.suppressMigration || c.reviewScopes[fn.body] != nil) {
		c.findReviewCandidates(fn.body, s)
	}
	c.findMigrationTimeouts(fn.body, s)
	result := c.flowBody(fn.body, s)
	if c.explainMigration && !s.bubble && !s.background && len(s.tests) != 0 {
		c.explainMigrationCandidate(fn.body)
	}
	c.visited[key] = result
	return result
}

func (c *checker) call(call *ast.CallExpr, s *state) {
	if value, known := c.boundArgument(call.Fun, *s); known {
		s.async = c.invokeArgument(value, *s, c.arguments(call.Args, *s), nil, call) || s.async
		return
	}
	if c.callTestifySuite(call, *s) {
		return
	}
	if c.named(call.Fun, "testing/synctest", "Test") || c.named(call.Fun, "testing/synctest", "Run") {
		if s.bubble && c.checks&checkST002 != 0 {
			c.report(call, "ST002", "cannot start a synctest bubble from inside another bubble")
		}
		index := 1
		if c.named(call.Fun, "testing/synctest", "Run") {
			index = 0
		}
		if index < len(call.Args) {
			inner := *s
			inner.bubble, inner.background, inner.async = true, false, false
			var callbackT *testContext
			if index == 1 {
				callbackT = &testContext{bubble: true, synctest: true}
			}
			c.callback(call.Args[index], inner, callbackT)
		}
		return
	}
	c.checkBubbleOnly(call.Fun, call, *s)
	if c.checks&migrationChecks != 0 && !s.bubble && !s.background && !s.suppressMigration && c.supportsSynctest() {
		if c.checks&checkST100 != 0 && s.async && !s.suppressSleep && c.named(call.Fun, "time", "Sleep") && c.positiveSleep(call) {
			c.report(call, "ST100", "consider synctest.Test and explicit synchronization for this sleep after starting asynchronous work; verify bubble compatibility", c.migrationFixes[call]...)
		}
		if c.checks&checkST101 != 0 && c.timeouts[call] {
			c.report(call, "ST101", "consider synctest.Test for this timeout-based channel assertion; verify that the channel and its producers can run in the same bubble", c.migrationFixes[call]...)
		}
	}
	if c.named(call.Fun, "context", "AfterFunc") || c.named(call.Fun, "time", "AfterFunc") {
		s.async = true
		// Context cancellation may happen in a different bubble. Its callback
		// cannot be assigned an execution context from registration alone.
		if c.named(call.Fun, "time", "AfterFunc") && len(call.Args) == 2 {
			worker := *s
			worker.background = true
			c.callback(call.Args[1], worker, nil)
		}
	}
	method, receiver, args := c.methodCall(call)
	if method != nil && method.Pkg() != nil {
		if method.Pkg().Path() == "sync" && method.Name() == "Go" && len(args) == 1 {
			s.async = true
			worker := *s
			worker.background = true
			c.callback(args[0], worker, nil)
		}
		if method.Pkg().Path() == "testing" && isTestingT(c.pass.TypesInfo.TypeOf(receiver)) {
			context, known := c.testContext(receiver, *s)
			if known && context.synctest && c.checks&checkST003 != 0 {
				switch method.Name() {
				case "Run", "Parallel", "Deadline":
					c.report(call, "ST003", "testing.T."+method.Name()+" must not be called on the *testing.T provided by synctest.Test", c.parallelFixes[call]...)
				}
			}
			index := -1
			if method.Name() == "Run" {
				index = 1
			} else if method.Name() == "Cleanup" {
				index = 0
			}
			if index >= 0 && index < len(args) {
				inner := *s
				inner.async = false
				inner.suppressSleep = false
				var callbackT *testContext
				if method.Name() == "Cleanup" {
					if !known {
						return
					}
					// Cleanup runs with its owning T, possibly after the
					// registering goroutine's bubble has exited.
					inner.bubble = context.bubble
				} else {
					// Run creates an ordinary T in the caller's bubble.
					callbackT = &testContext{bubble: s.bubble}
					if callback, ok := c.callable(args[index]); ok {
						if _, independent := c.contextProofs[callback.body]; independent && !c.reviewBarriers[callback.body] {
							// Its SSA result describes a separate bubble boundary,
							// with parent captures left unknown.
							inner.suppressMigration = false
						}
					}
				}
				c.callback(args[index], inner, callbackT)
			}
		}
	}
	if fn, ok := c.callable(call.Fun); ok {
		if method == nil {
			args = call.Args
		}
		// A method expression includes its receiver as the first argument,
		// while the declaration's parameter list contains only explicit args.
		inner := *s
		if method != nil {
			receiverObject := method.Origin().Type().(*types.Signature).Recv()
			if context, known := c.testContext(receiver, *s); known && !c.assigned[receiverObject] {
				inner.tests = maps.Clone(s.tests)
				inner.tests[receiverObject] = context
			}
		}
		s.async = c.invoke(fn, inner, args, nil) || s.async
	} else if target, recv := c.misuseTarget(call.Fun); target != nil && target.Program != nil {
		closure := &misuseClosure{target: target}
		if recv != nil {
			closure.receiver = c.argument(recv, *s)
		}
		s.async = c.invokeMisuse(closure, *s, c.arguments(call.Args, *s), nil, call) || s.async
	}
}

func (c *checker) supportsSynctest() bool {
	v := c.pass.Pkg.GoVersion()
	return v == "" || version.Compare(v, "go1.25") >= 0
}

func (c *checker) positiveSleep(call *ast.CallExpr) bool {
	if len(call.Args) != 1 {
		return false
	}
	value := c.pass.TypesInfo.Types[call.Args[0]].Value
	return value == nil || constant.Sign(value) > 0
}

func receive(comm ast.Stmt) ast.Expr {
	var expr ast.Expr
	switch stmt := comm.(type) {
	case *ast.ExprStmt:
		expr = stmt.X
	case *ast.AssignStmt:
		if len(stmt.Rhs) == 1 {
			expr = stmt.Rhs[0]
		}
	}
	if expr != nil {
		if unary, ok := ast.Unparen(expr).(*ast.UnaryExpr); ok && unary.Op == token.ARROW {
			return ast.Unparen(unary.X)
		}
	}
	return nil
}

func (c *checker) report(node ast.Node, code, message string, fixes ...analysis.SuggestedFix) {
	if c.checks&checkID(code) == 0 {
		return
	}
	if c.reported[node.Pos()] == nil {
		c.reported[node.Pos()] = make(map[string]bool)
	}
	if c.reported[node.Pos()][code] {
		return
	}
	c.reported[node.Pos()][code] = true
	var related []analysis.RelatedInformation
	if code == "ST100" || code == "ST101" || code == "ST102" {
		related = append(c.migrationEntryInformation(node), c.migrationContextInformation(node)...)
	}
	if code == "ST102" {
		if scope := c.reviewScope(node); scope != nil {
			message += "; keep the leading defers outside the proposed bubble"
			related = append(related, scope.information()...)
		}
	}
	c.pass.Report(analysis.Diagnostic{
		Pos: node.Pos(), End: node.End(), Category: code, Message: code + ": " + message,
		SuggestedFixes: fixes,
		Related:        related,
	})
}
