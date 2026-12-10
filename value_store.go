package bubblelint

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/types"
	"maps"
	"sort"
)

// A location identifies a variable, independently of the path visiting it.
// Closures retain locations; only the path's store owns their current values.
// Only mutable captures need cells; ordinary locals stay in CFG bindings.
// Local AST bindings and imported fact slots use the same store.
type valueLocation struct {
	frame any
	key   any
}

func (l valueLocation) identity() string {
	if object, ok := l.key.(types.Object); ok {
		return fmt.Sprintf("%p/o%d", l.frame, object.Pos())
	}
	return fmt.Sprintf("%p/%v", l.frame, l.key)
}

type valueStore struct {
	values    map[valueLocation]argumentValue
	cleanups  map[*cleanupOwner]*cleanupStack
	history   *cleanupHistory
	exit      callExit
	recovered bool
}

func newValueStore() *valueStore {
	return &valueStore{values: make(map[valueLocation]argumentValue), cleanups: make(map[*cleanupOwner]*cleanupStack), exit: returnsNormally}
}

func (s *valueStore) clone() *valueStore {
	if s == nil {
		return newValueStore()
	}
	return &valueStore{values: maps.Clone(s.values), cleanups: maps.Clone(s.cleanups), history: s.history, exit: s.exit, recovered: s.recovered}
}

func (s *valueStore) read(location valueLocation) argumentValue {
	if s == nil {
		return argumentValue{}
	}
	return s.values[location]
}

func (s *valueStore) write(location valueLocation, value argumentValue) {
	s.values[location] = value
}

func (s *valueStore) replace(other *valueStore) {
	// Every producer passes a fresh joined/replayed store; transfer its maps.
	s.values = other.values
	s.cleanups, s.history = other.cleanups, other.history
	s.exit, s.recovered = other.exit, other.recovered
}

func (s *valueStore) effectKey(callbacks []argumentValue) string {
	locations := make(map[valueLocation]bool)
	seen := make(map[any]bool)
	var visit func(argumentValue, int)
	visit = func(value argumentValue, depth int) {
		if depth >= maxCallbackDepth || len(seen) >= 256 {
			return
		}
		if choices := value.alternatives; choices != nil && !seen[choices] {
			seen[choices] = true
			for _, option := range choices.values {
				visit(option, depth)
			}
		}
		reference := func(location valueLocation) {
			if !locations[location] {
				locations[location] = true
				visit(s.read(location), depth+1)
			}
		}
		if callback := value.local; callback != nil && !seen[callback] {
			seen[callback] = true
			for _, ref := range callback.refs {
				reference(ref.location())
			}
			for _, captured := range callback.values {
				visit(captured, depth+1)
			}
		}
		if callback := value.remote; callback != nil && !seen[callback] {
			seen[callback] = true
			for _, ref := range callback.refs {
				if ref.frame != nil {
					reference(ref.location())
				}
			}
			for _, captured := range callback.captures {
				visit(captured, depth+1)
			}
		}
	}
	for _, callback := range callbacks {
		visit(callback, 0)
	}
	var entries []string
	for location := range locations {
		value := s.read(location)
		entries = append(entries, location.identity()+"="+value.key(s))
	}
	sort.Strings(entries)
	hash := sha256.New()
	for _, entry := range entries {
		fmt.Fprintln(hash, entry)
	}
	fmt.Fprintln(hash, s.cleanupKey())
	fmt.Fprintln(hash, s.exit, s.recovered)
	return hex.EncodeToString(hash.Sum(nil))
}

// Joins are conservative at function returns. Within a function, CFG points
// keep stores separate, so a write in one branch cannot affect its sibling.
func joinValueStores(stores []*valueStore) *valueStore {
	if len(stores) == 0 {
		return nil
	}
	result := stores[0].clone()
	for _, store := range stores[1:] {
		result.exit |= store.exit
		result.recovered = result.recovered || store.recovered
		for location, value := range store.values {
			if before, exists := result.values[location]; exists {
				value = joinArgument(before, value)
			}
			result.values[location] = value
		}
		for owner, stack := range result.cleanups {
			result.cleanups[owner] = joinCleanupStacks(stack, store.cleanups[owner])
		}
		for owner, stack := range store.cleanups {
			if _, exists := result.cleanups[owner]; !exists {
				result.cleanups[owner] = joinCleanupStacks(nil, stack)
			}
		}
		if result.history != store.history {
			result.history = &cleanupHistory{parents: []*cleanupHistory{result.history, store.history}}
		}
	}
	return result
}

func joinArgument(left, right argumentValue) argumentValue {
	if left == right {
		return left
	}
	if left.resource != nil && right.resource != nil && *left.resource == *right.resource {
		return left
	}
	if left.scalar.Kind != 0 && left.scalar == right.scalar {
		return argumentValue{scalar: left.scalar}
	}
	if left.collection != nil && right.collection != nil && *left.collection == *right.collection {
		return argumentValue{collection: left.collection}
	}
	if left.test != nil && right.test != nil && *left.test == *right.test {
		return argumentValue{test: left.test}
	}
	if left.local != nil && left.local == right.local || left.remote != nil && left.remote == right.remote {
		return left
	}
	if left.hasIdentity() || right.hasIdentity() {
		return joinIdentities(left, right)
	}
	return argumentValue{}
}

// A cached call replays its writes rather than replacing unrelated caller
// state with the store from an earlier invocation.
type callOutcome struct {
	async     bool
	writes    map[valueLocation]argumentValue
	cleanups  *cleanupPlan
	exit      callExit
	recovered bool
}

func (s *valueStore) outcome(before *valueStore, async bool) callOutcome {
	outcome := callOutcome{async: async, cleanups: cleanupEffects(s.history, before.history), exit: s.exit, recovered: s.recovered}
	for location, value := range s.values {
		if previous, exists := before.values[location]; exists && previous == value {
			continue
		}
		if outcome.writes == nil {
			outcome.writes = make(map[valueLocation]argumentValue)
		}
		outcome.writes[location] = value
	}
	return outcome
}

func (o callOutcome) apply(store *valueStore, recoverable bool) {
	parentRecovered := store.recovered
	for location, value := range o.writes {
		store.write(location, value)
	}
	o.cleanups.apply(store)
	store.exit = o.exit
	store.recovered = parentRecovered
	if recoverable {
		store.recovered = o.recovered
	}
}

// Ordinary local cells die at return. Retain cells referenced by a callback
// written into an outer variable; they are part of that closure's lifetime.
func (s *valueStore) release(frame any, before *cleanupHistory) {
	s.freezeReturned(frame, before)
	live := make(map[valueLocation]bool)
	seen := make(map[any]bool)
	var mark func(argumentValue)
	var reference func(valueLocation)
	reference = func(location valueLocation) {
		if live[location] {
			return
		}
		live[location] = true
		mark(s.read(location))
	}
	mark = func(value argumentValue) {
		if choices := value.alternatives; choices != nil && !seen[choices] {
			seen[choices] = true
			for _, option := range choices.values {
				mark(option)
			}
		}
		if closure := value.local; closure != nil && !seen[closure] {
			seen[closure] = true
			for _, captured := range closure.values {
				mark(captured)
			}
			for _, ref := range closure.refs {
				reference(ref.location())
			}
		}
		if closure := value.remote; closure != nil && !seen[closure] {
			seen[closure] = true
			for _, captured := range closure.captures {
				mark(captured)
			}
			for _, ref := range closure.refs {
				if ref.frame != nil {
					reference(ref.location())
				}
			}
		}
	}
	for location, value := range s.values {
		if location.frame != frame {
			mark(value)
		}
	}
	for _, stack := range s.cleanups {
		stack.visit(func(_ string, node cleanupNode) { mark(node.call.value) })
	}
	for location := range s.values {
		if location.frame == frame && !live[location] {
			delete(s.values, location)
		}
	}
}
