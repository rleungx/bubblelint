package bubblelint

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"

	"golang.org/x/tools/go/cfg"
)

// flowStep records a reachable CFG block and its incoming async state. Keeping
// both states separate avoids carrying work from a returning branch into the
// fallthrough branch. Scalar bindings specialize reachable paths, with a hard
// per-function state budget for cyclic or combinatorial inputs.
type flowStep struct {
	block        *cfg.Block
	async        bool
	out          bool
	exit         bool
	entry        bool
	defers       []deferredCall
	input        state
	output       state
	predecessors []*flowStep
}

type deferredCall struct {
	call     *ast.CallExpr
	bindings state
	function argumentValue
	args     []argumentValue
}

const flowStateBudget = 4096

func cloneState(s state) state {
	s.tests = maps.Clone(s.tests)
	s.values = maps.Clone(s.values)
	s.references = maps.Clone(s.references)
	s.store = s.store.clone()
	return s
}

func refreshState(s state) state {
	s.values, s.tests = maps.Clone(s.values), maps.Clone(s.tests)
	for obj, reference := range s.references {
		value := reference.read(s.store)
		s.values[obj] = value
		delete(s.tests, obj)
		if value.test != nil {
			if s.tests == nil {
				s.tests = make(map[types.Object]testContext)
			}
			s.tests[obj] = *value.test
		}
	}
	return s
}

// controlFlow normalizes range edges once for local execution and exported facts.
func (c *checker) controlFlow(body *ast.BlockStmt) (*cfg.CFG, map[*ast.RangeStmt]bool, map[*cfg.Block]flowPredicate) {
	graph := cfg.New(body, func(call *ast.CallExpr) bool {
		stops, _ := c.flowTermination(call)
		return !stops
	})
	bounded := c.flowRanges(graph)
	return graph, bounded, c.flowPredicates(body, graph)
}

func (c *checker) flowBody(body *ast.BlockStmt, initial state) bool {
	callerStore := initial.store
	before := initial.store.history
	graph, boundedRanges, predicates := c.controlFlow(body)
	edges := make([][]int, len(graph.Blocks))
	for i, block := range graph.Blocks {
		for _, next := range block.Succs {
			edges[i] = append(edges[i], int(next.Index))
		}
	}
	headers := cycleHeaders(edges)
	widenings := make(map[*cfg.Block]*valueWidening[types.Object])
	converge := func(block *cfg.Block, s state) state {
		s = refreshState(s)
		if headers[block.Index] {
			widening := widenings[block]
			if widening == nil {
				widening = new(valueWidening[types.Object])
				widenings[block] = widening
			}
			s.values = widening.apply(s.values)
			s.store = s.store.clone()
			for obj, reference := range s.references {
				s.store.write(reference.location(), s.values[obj])
			}
		}
		return s
	}
	initial = converge(graph.Blocks[0], initial)
	// go/cfg puts select receive assignments in the evaluation block and
	// repeats their first LHS in the selected case. The RHS is evaluated
	// before selecting; all LHS expressions are evaluated only in that case.
	selectAssignments := make(map[*ast.AssignStmt]bool)
	var loopStack []bool
	loopDepth := 0
	cyclicDefers, hasGoto := false, false
	ast.Inspect(body, func(node ast.Node) bool {
		if node == nil {
			if loopStack[len(loopStack)-1] {
				loopDepth--
			}
			loopStack = loopStack[:len(loopStack)-1]
			return false
		}
		if _, ok := node.(*ast.FuncLit); ok {
			return false
		}
		loop := false
		switch stmt := node.(type) {
		case *ast.ForStmt:
			loop = true
		case *ast.RangeStmt:
			loop = !boundedRanges[stmt]
		case *ast.DeferStmt:
			cyclicDefers = cyclicDefers || loopDepth > 0
		case *ast.BranchStmt:
			hasGoto = hasGoto || stmt.Tok == token.GOTO
		}
		loopStack = append(loopStack, loop)
		if loop {
			loopDepth++
		}
		if clause, ok := node.(*ast.CommClause); ok {
			if assign, ok := clause.Comm.(*ast.AssignStmt); ok {
				selectAssignments[assign] = true
			}
		}
		return true
	})
	type point struct {
		block    *cfg.Block
		async    bool
		bindings string
	}
	entry := &flowStep{block: graph.Blocks[0], async: initial.async, input: initial, entry: true}
	steps := map[point]*flowStep{{entry.block, entry.async, argumentBindingsKey(initial.tests, initial.values, initial.store) + initial.store.cleanupKey()}: entry}
	queue := []*flowStep{entry}
	var exits []*flowStep
	var aborted []*valueStore
	truncated := false
	recordExit := func(step *flowStep, current state) {
		if exit := current.store.exit & (panics | goexits); exit != 0 {
			path := cloneState(current)
			path.store.exit = exit
			exits = append(exits, &flowStep{block: step.block, entry: step.entry, exit: true, out: current.async, output: path, defers: append([]deferredCall{}, step.defers...), predecessors: append([]*flowStep{}, step.predecessors...)})
		}
		if exit := current.store.exit & (exitsProcess | blocksForever); exit != 0 {
			path := current.store.clone()
			path.exit = exit
			aborted = append(aborted, path)
		}
	}
	hasDefers := false
	var deferValues []argumentValue
	for head := 0; head < len(queue); head++ {
		step := queue[head]
		// The point owns its input. Successors receive independent snapshots.
		current := step.input
		current.async = step.async
		if predicates[step.block].Kind == 'f' {
			loop := step.block.Stmt.(*ast.RangeStmt)
			c.checkResource(c.argument(loop.X, current), current, loop.X, "range over channel")
		}
		for _, node := range step.block.Nodes {
			func() {
				if deferred, ok := node.(*ast.DeferStmt); ok {
					// Evaluate the function and arguments at registration, but
					// execute the call only while unwinding a reachable exit.
					function, args, prepared := c.prepareTimerCall(deferred.Call, &current)
					if !prepared {
						c.walkCallInputs(deferred.Call, &current)
						function, args = c.argument(deferred.Call.Fun, current), c.arguments(deferred.Call.Args, current)
					}
					if current.store.exit.continues() {
						step.defers = append(step.defers, deferredCall{call: deferred.Call, bindings: current, function: function, args: args})
						deferValues = append(deferValues, function)
						deferValues = append(deferValues, args...)
						hasDefers = true
					}
					return
				}
				if assign, ok := node.(*ast.AssignStmt); ok && selectAssignments[assign] {
					for _, rhs := range assign.Rhs {
						c.walk(rhs, &current)
					}
					return
				}
				if step.block.Kind == cfg.KindSelectCaseBody {
					clause := step.block.Stmt.(*ast.CommClause)
					if assign, ok := clause.Comm.(*ast.AssignStmt); ok && node == assign.Lhs[0] {
						for _, lhs := range assign.Lhs {
							c.walk(lhs, &current)
						}
						binding, _ := bindingOf(assign)
						c.bindValues(binding, &current)
						return
					}
				}
				c.walk(node, &current)
			}()
			if current.store.exit != returnsNormally {
				recordExit(step, current)
				if !current.store.exit.continues() {
					break
				}
				current.store.exit = returnsNormally
			}
		}
		step.out = current.async
		step.output = current
		step.exit = current.store.exit.continues() && step.block.Return() != nil
		if current.store.exit.continues() && !step.exit && len(step.block.Succs) == 0 && len(step.block.Nodes) > 0 {
			if stmt, ok := step.block.Nodes[len(step.block.Nodes)-1].(*ast.ExprStmt); ok {
				if call, ok := ast.Unparen(stmt.X).(*ast.CallExpr); ok {
					_, step.exit = c.flowTermination(call)
				}
			}
		}
		if step.exit {
			exits = append(exits, step)
		}
		if !current.store.exit.continues() {
			continue
		}
		for _, successor := range c.flowSuccessorsIn(step.block, current, predicates) {
			incoming := converge(successor, current)
			key := point{successor, incoming.async, argumentBindingsKey(incoming.tests, incoming.values, incoming.store) + incoming.store.cleanupKey()}
			next := steps[key]
			if next == nil {
				if len(queue) >= flowStateBudget {
					truncated = true
					continue
				}
				// converge already owns refreshed bindings and, at a cycle
				// header, a widened store. Copy only the remaining shared maps.
				incoming.references = maps.Clone(incoming.references)
				if !headers[successor.Index] {
					incoming.store = incoming.store.clone()
				}
				next = &flowStep{block: successor, async: incoming.async, input: incoming}
				steps[key] = next
				queue = append(queue, next)
			}
			next.predecessors = append(next.predecessors, step)
		}
	}
	result := false
	for _, store := range aborted {
		store.release(initial.frame, before)
	}
	returns := append([]*valueStore{}, aborted...)
	complete := func(store *valueStore) {
		c.finishCleanup(initial.finishing, store)
		store.release(initial.frame, before)
		returns = append(returns, store)
	}
	if !hasDefers {
		for _, exit := range exits {
			result = result || exit.out
			complete(exit.output.store)
		}
		if joined := joinValueStores(returns); joined != nil {
			callerStore.replace(joined)
		} else {
			callerStore.exit = blocksForever
		}
		if truncated {
			callerStore.exit |= exitUnknown
		}
		return result
	}
	// Walk reached paths backwards, executing deferred calls in LIFO order.
	// The second async bit includes effects of later defers. This needs at
	// most four states per CFG block, even with loops or conditional defers;
	// no deferred-call subsets or stacks become part of the analysis key.
	type unwind struct {
		step  *flowStep
		async bool
		exit  *flowStep
		store *valueStore
	}
	var pending []unwind
	for _, exit := range exits {
		pending = append(pending, unwind{exit, exit.out, exit, exit.output.store})
	}
	type unwindKey struct {
		step, exit *flowStep
		async      bool
		store      string
	}
	seen := make(map[unwindKey]bool)
	for head := 0; head < len(pending) && head < 4*flowStateBudget; head++ {
		item := pending[head]
		key := unwindKey{item.step, item.exit, item.async, item.store.effectKey(deferValues)}
		if seen[key] {
			continue
		}
		seen[key] = true
		current := initial
		current.store = item.store.clone()
		current.async = item.async
		// Unknown loop bounds may invent extra registrations in the CFG.
		// Keep misuse checks and async effects, but do not base a sleep
		// suggestion on an uncertain ordering of deferred calls.
		current.suppressSleep = current.suppressSleep || cyclicDefers || hasGoto
		processExit := false
		for i := len(item.step.defers) - 1; i >= 0; i-- {
			deferred := item.step.defers[i]
			call := deferred.call
			invocation := deferred.bindings
			invocation.store = current.store
			parentExit := current.store.exit
			parentRecovered := current.store.recovered
			current.store.recovered = false
			invocation.recoverable = parentExit&panics != 0
			invocation.async, invocation.suppressSleep = current.async, current.suppressSleep
			invocation.async = c.invokeArgument(deferred.function, invocation, deferred.args, nil, call, call.Ellipsis.IsValid()) || invocation.async
			current.async = invocation.async
			current.store.exit = deferredExit(parentExit, current.store.exit, current.store.recovered)
			current.store.recovered = parentRecovered
			if exit := current.store.exit & (exitsProcess | blocksForever); exit != 0 {
				path := current.store.clone()
				path.exit = exit
				returns = append(returns, path)
				current.store.exit &^= exitsProcess | blocksForever
				if current.store.exit == 0 {
					processExit = true
					break
				}
			}
			if stops, defers := c.flowTermination(call); stops && !defers {
				processExit = true
				break
			}
		}
		if processExit {
			continue
		}
		if item.step.entry {
			result = result || current.async
			complete(current.store)
		}
		for _, predecessor := range item.step.predecessors {
			pending = append(pending, unwind{predecessor, current.async, item.exit, current.store})
		}
	}
	if joined := joinValueStores(returns); joined != nil {
		callerStore.replace(joined)
	} else {
		callerStore.exit = blocksForever
	}
	if truncated {
		callerStore.exit |= exitUnknown
	}
	return result
}

// flowRanges preserves the zero/one-iteration bounds of constant integer
// ranges, which the general CFG represents with an unconstrained backedge.
// It also moves assignment LHS evaluation into the chosen iteration.
func (c *checker) flowRanges(graph *cfg.CFG) map[*ast.RangeStmt]bool {
	bounded := make(map[*ast.RangeStmt]bool)
	type rangeExit struct {
		stmt       *ast.RangeStmt
		body, done *cfg.Block
	}
	single := make(map[*cfg.Block]rangeExit)
	assignments := make(map[ast.Node]bool)
	iterationInputs := make(map[*cfg.Block][]ast.Node)
	for _, loop := range graph.Blocks {
		if loop.Kind != cfg.KindRangeLoop {
			continue
		}
		stmt := loop.Stmt.(*ast.RangeStmt)
		body, done := loop.Succs[0], loop.Succs[1]
		var lhs []ast.Node
		if stmt.Key != nil {
			lhs = append(lhs, stmt.Key)
			assignments[stmt.Key] = true
		}
		if stmt.Value != nil {
			lhs = append(lhs, stmt.Value)
			assignments[stmt.Value] = true
		}
		iterationInputs[body] = lhs
		value := c.pass.TypesInfo.Types[stmt.X].Value
		if value == nil || value.Kind() != constant.Int || constant.Compare(value, token.GTR, constant.MakeInt64(1)) {
			continue
		}
		bounded[stmt] = true
		if constant.Sign(value) <= 0 {
			loop.Succs = loop.Succs[1:]
			continue
		}
		single[loop] = rangeExit{stmt, body, done}
		loop.Succs = loop.Succs[:1]
	}
	for _, block := range graph.Blocks {
		filtered := block.Nodes[:0]
		for _, node := range block.Nodes {
			if !assignments[node] {
				filtered = append(filtered, node)
			}
		}
		block.Nodes = filtered
		if inputs := iterationInputs[block]; len(inputs) != 0 {
			binding := &ast.AssignStmt{Tok: token.ASSIGN}
			for _, input := range inputs {
				binding.Lhs = append(binding.Lhs, input.(ast.Expr))
				binding.Rhs = append(binding.Rhs, &ast.BadExpr{})
			}
			block.Nodes = append([]ast.Node{binding}, block.Nodes...)
		}
		for i, successor := range block.Succs {
			exit, ok := single[successor]
			if ok && (block == exit.body || block.Stmt != nil && block.Stmt.Pos() >= exit.stmt.Body.Pos() && block.Stmt.End() <= exit.stmt.Body.End()) {
				block.Succs[i] = exit.done
			}
		}
	}
	return bounded
}

func (c *checker) flowSuccessors(block *cfg.Block) []*cfg.Block {
	return c.flowSuccessorsIn(block, state{}, nil)
}

func (c *checker) flowSuccessorsIn(block *cfg.Block, s state, predicates map[*cfg.Block]flowPredicate) []*cfg.Block {
	predicate, known := predicates[block]
	if !known {
		predicate = flowPredicate{Kind: 'b', Left: flowCondition(block)}
	}
	if predicate.Left != nil || predicate.Right != nil {
		if value := c.predicateValue(predicate, s); value != 0 {
			if value == 3 {
				return nil
			}
			if value == 2 {
				return block.Succs[:1]
			}
			return block.Succs[1:]
		}
	}
	return block.Succs
}

// go/cfg orders true and false successors for if and for conditions.
func flowCondition(block *cfg.Block) ast.Expr {
	if len(block.Succs) != 2 || len(block.Nodes) == 0 {
		return nil
	}
	var condition ast.Expr
	switch stmt := block.Succs[0].Stmt.(type) {
	case *ast.IfStmt:
		if block.Succs[0].Kind == cfg.KindIfThen {
			condition = stmt.Cond
		}
	case *ast.ForStmt:
		if block.Succs[0].Kind == cfg.KindForBody {
			condition = stmt.Cond
		}
	}
	if condition != nil && block.Nodes[len(block.Nodes)-1] == condition {
		return condition
	}
	return nil
}

// Recognize direct calls that stop the current goroutine. The second result
// distinguishes panic/Goexit (which run defers) from process exit.
func (c *checker) flowTermination(call *ast.CallExpr) (stops, defers bool) {
	exit := c.callExit(call)
	return exit != 0, exit.unwinds()
}

func (c *checker) walkCallInputs(call *ast.CallExpr, s *state) {
	c.walk(call.Fun, s)
	for _, arg := range call.Args {
		if !s.store.exit.continues() {
			return
		}
		c.walk(arg, s)
	}
}

// walk evaluates expressions and individual non-control statements. Function
// bodies use flowBody so branches, returns and defers retain execution order.
func (c *checker) walk(node ast.Node, s *state) {
	ast.Inspect(node, func(node ast.Node) bool {
		if s.store != nil && !s.store.exit.continues() {
			return false
		}
		if expr, ok := node.(ast.Expr); ok && c.unevaluated(expr) {
			return false
		}
		if binding, ok := bindingOf(node); ok {
			for _, lhs := range binding.Left {
				c.walk(lhs, s)
			}
			for _, rhs := range binding.Right {
				c.walk(rhs, s)
			}
			if s.store.exit.continues() {
				c.bindValues(binding, s)
			}
			return false
		}
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.SendStmt:
			c.walk(n.Chan, s)
			channel := c.argument(n.Chan, *s)
			c.walk(n.Value, s)
			if channel.key(s.store) == c.argument(n.Chan, *s).key(s.store) {
				c.checkResource(channel, *s, n, "send on channel")
			}
			return false
		case *ast.UnaryExpr:
			if n.Op == token.ARROW {
				c.walk(n.X, s)
				c.checkResource(c.argument(n.X, *s), *s, n, "receive from channel")
				return false
			}
		case *ast.BinaryExpr:
			if n.Op == token.LAND || n.Op == token.LOR {
				c.walk(n.X, s)
				value := c.booleanValue(n.X, *s)
				if value == 0 || (n.Op == token.LAND) == (value == 2) {
					c.walk(n.Y, s)
				}
				return false
			}
		case *ast.GoStmt:
			function, args, prepared := c.prepareTimerCall(n.Call, s)
			if !prepared {
				c.walkCallInputs(n.Call, s)
				function, args = c.argument(n.Call.Fun, *s), c.arguments(n.Call.Args, *s)
			}
			s.async = true
			value := concurrentValue(function, s.store)
			for i := range args {
				args[i] = concurrentValue(args[i], s.store)
			}
			worker := *s
			worker.store = s.store.clone()
			worker.background = true
			c.invokeArgument(value, worker, args, nil, n.Call, n.Call.Ellipsis.IsValid())
			return false
		case *ast.CallExpr:
			if function, args, prepared := c.prepareTimerCall(n, s); prepared {
				s.async = c.invokeArgument(function, *s, args, nil, n, n.Ellipsis.IsValid()) || s.async
				return false
			}
			c.walkCallInputs(n, s)
			c.call(n, s)
			return false
		}
		return true
	})
}
