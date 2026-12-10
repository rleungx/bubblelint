package bubblelint

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"sort"
	"strings"
)

type cleanupOwner struct {
	bubbleID         *bubbleIdentity
	pos              token.Pos
	bubble, synctest bool
}

func testContextKey(context *testContext) string {
	key := fmt.Sprintf("%t/%t/%s", context.bubble, context.synctest, suiteTypeKey(context.suite))
	if context.owner != nil {
		key += fmt.Sprintf("/@%d/%p", context.owner.pos, context.bubbleID)
	}
	return key
}

func (c *checker) ownedTest(pos token.Pos, bubble, synctest bool, id *bubbleIdentity) *testContext {
	key := cleanupOwner{pos: pos, bubble: bubble, synctest: synctest, bubbleID: id}
	if c.cleanupOwners == nil {
		c.cleanupOwners = make(map[cleanupOwner]*cleanupOwner)
	}
	owner := c.cleanupOwners[key]
	if owner == nil {
		owner = &key
		c.cleanupOwners[key] = owner
	}
	return &testContext{bubble: bubble, synctest: synctest, owner: owner, bubbleID: id}
}

type cleanupRegistration struct {
	id     string
	value  argumentValue
	site   ast.Node
	policy state
}

// A cleanup stack is a finite graph of registrations. A repeated registration
// adds a backedge instead of growing an unbounded stack in a loop. Traversal
// remains sensitive to the store, so repeated callbacks can have distinct effects.
type cleanupNode struct {
	call     *cleanupRegistration
	previous map[string]bool
}

type cleanupStack struct {
	heads map[string]bool // the empty head is a completed stack
	nodes map[string]cleanupNode
}

func emptyCleanupStack() *cleanupStack {
	return &cleanupStack{heads: map[string]bool{"": true}, nodes: make(map[string]cleanupNode)}
}

func (stack *cleanupStack) clone() *cleanupStack {
	if stack == nil {
		return emptyCleanupStack()
	}
	return &cleanupStack{heads: maps.Clone(stack.heads), nodes: maps.Clone(stack.nodes)}
}

func (stack *cleanupStack) register(call *cleanupRegistration) *cleanupStack {
	result := stack.clone()
	node := result.nodes[call.id]
	node.call, node.previous = call, maps.Clone(node.previous)
	if node.previous == nil {
		node.previous = make(map[string]bool)
	}
	for head := range result.heads {
		node.previous[head] = true
	}
	result.nodes[call.id] = node
	result.heads = map[string]bool{call.id: true}
	return result
}

func joinCleanupStacks(left, right *cleanupStack) *cleanupStack {
	result := left.clone()
	other := right.clone()
	for head := range other.heads {
		result.heads[head] = true
	}
	for id, node := range other.nodes {
		if before, exists := result.nodes[id]; exists {
			node.previous = maps.Clone(node.previous)
			for previous := range before.previous {
				node.previous[previous] = true
			}
		}
		result.nodes[id] = node
	}
	return result
}

func (stack *cleanupStack) visit(visit func(string, cleanupNode)) {
	if stack == nil {
		return
	}
	seen := make(map[string]bool)
	var pending []string
	for head := range stack.heads {
		pending = append(pending, head)
	}
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		node := stack.nodes[id]
		visit(id, node)
		for previous := range node.previous {
			pending = append(pending, previous)
		}
	}
}

func (s *valueStore) cleanupKey() string {
	var keys []string
	for owner, stack := range s.cleanups {
		prefix := fmt.Sprintf("%d/%t/%t/%p", owner.pos, owner.bubble, owner.synctest, owner.bubbleID)
		for head := range stack.heads {
			keys = append(keys, prefix+"@"+head)
		}
		stack.visit(func(id string, node cleanupNode) {
			for previous := range node.previous {
				keys = append(keys, prefix+"/"+id+">"+previous)
			}
		})
	}
	sort.Strings(keys)
	return strings.Join(keys, ";")
}

func (c *checker) registerCleanup(context *testContext, value argumentValue, s state, site ast.Node) {
	if context.owner == nil {
		// Traces without a runtime owner (used for migration discovery) retain
		// their conservative callback traversal, without claiming an exit time.
		c.invokeArgument(futureValue(value, 0), s, nil, nil, site)
		return
	}
	identity := fmt.Sprintf("%d/%s/%s", site.Pos(), value.key(s.store), valueLocationKey(value))
	hash := sha256.Sum256([]byte(identity))
	policy := state{bubble: context.bubble, bubbleID: context.bubbleID, suppressMigration: s.suppressMigration, typeArgs: s.typeArgs}
	call := &cleanupRegistration{id: hex.EncodeToString(hash[:]), value: value, site: site, policy: policy}
	s.store.cleanupOperation(context.owner, call)
}

// References in different invocations remain different cleanup captures even
// when their registration-time scalar values happen to be equal.
func valueLocationKey(value argumentValue) string {
	seen := make(map[any]bool)
	var keys []string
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
		if callback := value.local; callback != nil && !seen[callback] {
			seen[callback] = true
			for _, ref := range callback.refs {
				keys = append(keys, ref.location().identity())
			}
			for _, captured := range callback.values {
				visit(captured, depth+1)
			}
		}
		if callback := value.remote; callback != nil && !seen[callback] {
			seen[callback] = true
			for _, ref := range callback.refs {
				if ref.frame != nil {
					keys = append(keys, ref.location().identity())
				}
			}
			for _, captured := range callback.captures {
				visit(captured, depth+1)
			}
		}
	}
	visit(value, 0)
	sort.Strings(keys)
	return strings.Join(keys, "/")
}

func (c *checker) finishCleanup(owner *cleanupOwner, store *valueStore) {
	if owner == nil || store.cleanups[owner] == nil || store.exit&(returnsNormally|panics|goexits|exitUnknown) == 0 {
		return
	}
	pending := []*valueStore{store.clone()}
	seen := make(map[string]bool)
	var completed []*valueStore
	if exit := store.exit & (exitsProcess | blocksForever); exit != 0 {
		path := store.clone()
		path.exit = exit
		completed = append(completed, path)
	}
	pending[0].exit &^= exitsProcess | blocksForever
	for head := 0; head < len(pending) && head < flowStateBudget; head++ {
		current := pending[head]
		var callbacks []argumentValue
		if stack := current.cleanups[owner]; stack != nil {
			stack.visit(func(_ string, node cleanupNode) { callbacks = append(callbacks, node.call.value) })
		}
		identity := current.effectKey(callbacks)
		if seen[identity] {
			continue
		}
		seen[identity] = true
		stack := current.cleanups[owner]
		if stack == nil {
			completed = append(completed, current)
			continue
		}
		var heads []string
		for next := range stack.heads {
			heads = append(heads, next)
		}
		sort.Strings(heads)
		for _, next := range heads {
			path := current.clone()
			if next == "" {
				path.cleanupOperation(owner, nil)
				completed = append(completed, path)
				continue
			}
			node := stack.nodes[next]
			rest := stack.clone()
			rest.heads = maps.Clone(node.previous)
			path.cleanups[owner] = rest
			invocation := node.call.policy
			invocation.store = path
			parentExit := path.exit
			parentRecovered := path.recovered
			path.exit, path.recovered = returnsNormally, false
			c.invokeArgument(node.call.value, invocation, nil, nil, node.call.site)
			path.exit = deferredExit(parentExit, path.exit, false)
			path.recovered = parentRecovered
			if exit := path.exit & (exitsProcess | blocksForever); exit != 0 {
				aborted := path.clone()
				aborted.exit = exit
				completed = append(completed, aborted)
			}
			path.exit &^= exitsProcess | blocksForever
			if path.exit != 0 {
				pending = append(pending, path)
			}
		}
	}
	if joined := joinValueStores(completed); joined != nil {
		store.replace(joined)
	} else {
		store.exit = blocksForever
	}
}

// Histories form a persistent effect graph. A cached call stores the suffix
// relative to its input history, then replays that suffix onto the current
// caller's stack; it never restores an earlier caller's cleanup list.
type cleanupHistory struct {
	owner   *cleanupOwner
	call    *cleanupRegistration // nil with an owner completes that owner's stack
	parents []*cleanupHistory    // a join has no owner
}

type cleanupPlan struct {
	owner   *cleanupOwner
	call    *cleanupRegistration
	parents []*cleanupPlan
}

func (s *valueStore) cleanupOperation(owner *cleanupOwner, call *cleanupRegistration) {
	if call == nil {
		delete(s.cleanups, owner)
	} else {
		s.cleanups[owner] = s.cleanups[owner].register(call)
	}
	s.history = &cleanupHistory{owner: owner, call: call, parents: []*cleanupHistory{s.history}}
}

func cleanupEffects(history, before *cleanupHistory) *cleanupPlan {
	memo := make(map[*cleanupHistory]*cleanupPlan)
	var suffix func(*cleanupHistory) *cleanupPlan
	suffix = func(node *cleanupHistory) *cleanupPlan {
		if node == nil || node == before {
			return nil
		}
		if plan, exists := memo[node]; exists {
			return plan
		}
		plan := &cleanupPlan{owner: node.owner, call: node.call}
		memo[node] = plan
		for _, parent := range node.parents {
			plan.parents = append(plan.parents, suffix(parent))
		}
		return plan
	}
	return suffix(history)
}

func (plan *cleanupPlan) apply(store *valueStore) {
	if plan == nil {
		return
	}
	base := store.clone()
	memo := make(map[*cleanupPlan]*valueStore)
	var replay func(*cleanupPlan) *valueStore
	replay = func(node *cleanupPlan) *valueStore {
		if node == nil {
			return base.clone()
		}
		if result, exists := memo[node]; exists {
			return result
		}
		var parents []*valueStore
		for _, parent := range node.parents {
			parents = append(parents, replay(parent))
		}
		result := joinValueStores(parents)
		if result == nil {
			result = base.clone()
		}
		if node.owner != nil {
			result.cleanupOperation(node.owner, node.call)
		}
		memo[node] = result
		return result
	}
	store.replace(replay(plan))
}
