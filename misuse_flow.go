package bubblelint

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"sort"
)

// Each point is a reached block specialized by immutable argument bindings.
// Cycles reuse points instead of unrolling loops or growing defer stacks.
type misusePoint struct {
	block        int
	inputs       map[int]argumentValue
	store        *valueStore
	defers       []misuseCall
	predecessors []*misusePoint
	output       *valueStore
	entry        bool
}

func misuseBindingsKey(inputs map[int]argumentValue, store *valueStore) string {
	slots := make([]int, 0, len(inputs))
	for slot := range inputs {
		slots = append(slots, slot)
	}
	sort.Ints(slots)
	key := sha256.New()
	for _, slot := range slots {
		fmt.Fprintf(key, "%d:%s;", slot, inputs[slot].key(store))
	}
	fmt.Fprintln(key, store.cleanupKey())
	return hex.EncodeToString(key.Sum(nil))
}

func (e *misuseEvaluation) program(program *misuseProgram, inputs map[int]argumentValue, references map[int]valueReference[int], s state) {
	if len(program.Blocks) == 0 {
		return
	}
	callerStore := s.store
	parentRecovered := s.store.recovered
	before := s.store.history
	s.store = callerStore.clone()
	s.store.exit, s.store.recovered = returnsNormally, false
	parent, parentReferences := e.frame, e.references
	frame := &valueFrame[int]{}
	references = maps.Clone(references)
	for _, slot := range program.Cells {
		if _, captured := references[slot]; !captured {
			references[slot] = valueReference[int]{frame: frame, key: slot}
			s.store.write(references[slot].location(), inputs[slot])
		}
	}
	e.frame, e.references = frame, references
	defer func() { e.frame, e.references = parent, parentReferences }()
	edges := make([][]int, len(program.Blocks))
	for i, block := range program.Blocks {
		edges[i] = block.Successors
	}
	headers := cycleHeaders(edges)
	widenings := make(map[int]*valueWidening[int])
	converge := func(block int, values map[int]argumentValue, store *valueStore) (map[int]argumentValue, *valueStore) {
		values = maps.Clone(values)
		for slot, reference := range references {
			values[slot] = reference.read(store)
		}
		if !headers[block] {
			return values, store
		}
		widening := widenings[block]
		if widening == nil {
			widening = new(valueWidening[int])
			widenings[block] = widening
		}
		values = widening.apply(values)
		store = store.clone()
		for slot, reference := range references {
			store.write(reference.location(), values[slot])
		}
		return values, store
	}
	inputs, s.store = converge(0, inputs, s.store)

	type key struct {
		block    int
		bindings string
	}
	entry := &misusePoint{inputs: inputs, store: s.store, entry: true}
	reached := map[key]*misusePoint{{0, misuseBindingsKey(inputs, s.store)}: entry}
	queue := []*misusePoint{entry}
	var exits []*misusePoint
	var aborted []*valueStore
	recordExit := func(point *misusePoint, store *valueStore) {
		if exit := store.exit & (panics | goexits); exit != 0 {
			path := store.clone()
			path.exit = exit
			exits = append(exits, &misusePoint{block: point.block, entry: point.entry, output: path, defers: append([]misuseCall{}, point.defers...), predecessors: append([]*misusePoint{}, point.predecessors...)})
		}
		if exit := store.exit & (exitsProcess | blocksForever | exitUnknown); exit != 0 {
			path := store.clone()
			path.exit = exit
			aborted = append(aborted, path)
		}
	}
	hasDefers := false
	var deferValues []argumentValue
	for head := 0; head < len(queue); head++ {
		e.left--
		if e.left < 0 {
			path := queue[head].store.clone()
			path.exit = exitUnknown
			aborted = append(aborted, path)
			break
		}
		point := queue[head]
		block := program.Blocks[point.block]
		values := point.inputs
		current := s
		current.store = point.store
		stopped := false
		for _, step := range block.Steps {
			e.left--
			if e.left < 0 {
				current.store.exit = exitUnknown
				recordExit(point, current.store)
				stopped = true
				break
			}
			switch step.Kind {
			case 'x':
				stopped = true
				current.store.exit = exitUnknown
				recordExit(point, current.store)
			case 'a':
				evaluated := make([]argumentValue, len(step.Values))
				for i, value := range step.Values {
					evaluated[i] = e.expression(value, values, current)
				}
				if !current.store.exit.continues() {
					break
				}
				for _, binding := range step.Bindings {
					var value argumentValue
					if binding.Value >= 0 {
						value = evaluated[binding.Value]
					}
					values[binding.Slot] = value
					if reference, shared := references[binding.Slot]; shared {
						current.store.write(reference.location(), value)
					}
				}
			case 'd':
				call := e.prepare(step.Expr, values, current)
				if current.store.exit.continues() {
					point.defers = append(point.defers, call)
					hasDefers = true
					deferValues = append(deferValues, call.function)
					deferValues = append(deferValues, call.args...)
				}
			case 'g':
				call := e.prepare(step.Expr, values, current)
				call.function = concurrentValue(call.function, current.store)
				for i := range call.args {
					call.args[i] = concurrentValue(call.args[i], current.store)
				}
				worker := current
				worker.store = current.store.clone()
				e.async, worker.background = true, true
				e.invoke(call, worker)
			default:
				e.expression(step.Expr, values, current)
			}
			if current.store.exit != returnsNormally && !stopped {
				recordExit(point, current.store)
				if !current.store.exit.continues() {
					stopped = true
					break
				}
				current.store.exit = returnsNormally
			}
			if stopped {
				break
			}
		}
		// Unresolved effects retain their prefix without inventing an exit.
		if stopped {
			continue
		}
		point.output = current.store
		if block.Exit {
			exits = append(exits, point)
		}
		successors := block.Successors
		if block.Condition != nil {
			condition := e.expression(block.Condition, values, current).scalar.truth()
			if condition == 3 {
				successors = nil
			}
			if condition == 2 {
				successors = successors[:1]
			}
			if condition == 1 {
				successors = successors[1:]
			}
		}
		for _, successor := range successors {
			incoming, store := converge(successor, values, current.store)
			identity := key{successor, misuseBindingsKey(incoming, store)}
			next := reached[identity]
			if next == nil {
				if !headers[successor] {
					store = store.clone()
				}
				next = &misusePoint{block: successor, inputs: incoming, store: store}
				reached[identity] = next
				queue = append(queue, next)
			}
			next.predecessors = append(next.predecessors, point)
		}
	}
	// Only paths that reach a real return/Goexit/panic unwind their defers.
	// Reverse reachability keeps this bounded even for conditional loop defers.
	returns := append([]*valueStore{}, aborted...)
	commit := func() {
		for _, store := range returns {
			if store.exit.continues() || store.exit.unwinds() {
				e.c.finishCleanup(s.finishing, store)
			}
			store.release(frame, before)
		}
		if joined := joinValueStores(returns); joined != nil {
			callerStore.replace(joined)
		} else {
			callerStore.exit = blocksForever
		}
		if !s.recoverable {
			callerStore.recovered = parentRecovered
		}
	}
	if !hasDefers {
		for _, exit := range exits {
			returns = append(returns, exit.output)
		}
		commit()
		return
	}
	type unwind struct {
		point, exit *misusePoint
		store       *valueStore
	}
	pending := make([]unwind, 0, len(exits))
	for _, exit := range exits {
		pending = append(pending, unwind{exit, exit, exit.output})
	}
	type unwindKey struct {
		point, exit *misusePoint
		store       string
	}
	seen := make(map[unwindKey]bool)
	for head := 0; head < len(pending); head++ {
		item := pending[head]
		key := unwindKey{item.point, item.exit, item.store.effectKey(deferValues)}
		if seen[key] {
			continue
		}
		seen[key] = true
		e.left--
		if e.left < 0 {
			path := item.store.clone()
			path.exit = exitUnknown
			returns = append(returns, path)
			break
		}
		current := s
		current.store = item.store.clone()
		processExit := false
		for i := len(item.point.defers) - 1; i >= 0; i-- {
			call := item.point.defers[i]
			parentExit := current.store.exit
			parentRecovered := current.store.recovered
			current.store.exit = returnsNormally
			current.store.recovered = false
			e.invokeWithRecovery(call, current, parentExit&panics != 0)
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
		}
		if !processExit {
			if item.point.entry {
				returns = append(returns, current.store)
			}
			for _, predecessor := range item.point.predecessors {
				pending = append(pending, unwind{predecessor, item.exit, current.store})
			}
		}
	}
	commit()
}
