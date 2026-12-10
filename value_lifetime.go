package bubblelint

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
)

// A nonescaping cell with no captured writer cannot change after its frame
// returns. Freeze that cell separately on each return path, before joining
// outcomes. Writable captures retain their locations and remain live.
func (s *valueStore) freezeReturned(frame any, before *cleanupHistory) {
	values := make(map[any]argumentValue)
	parents := make(map[any][]any)
	needed := make(map[any]bool)
	var pending []any
	var collect func(argumentValue)
	identity := func(value argumentValue) any {
		if value.alternatives != nil {
			return value.alternatives
		}
		if value.local != nil {
			return value.local
		}
		if value.remote != nil {
			return value.remote
		}
		return nil
	}
	collect = func(value argumentValue) {
		id := identity(value)
		if id == nil {
			return
		}
		if _, exists := values[id]; exists {
			return
		}
		values[id] = value
		child := func(captured argumentValue) {
			if childID := identity(captured); childID != nil {
				parents[childID] = append(parents[childID], id)
				collect(captured)
			}
		}
		if choices := value.alternatives; choices != nil {
			for _, option := range choices.values {
				child(option)
			}
		}
		reference := func(location valueLocation, writable bool) {
			captured := s.read(location)
			if location.frame == frame && !writable && identity(captured) == nil && !needed[id] {
				needed[id] = true
				pending = append(pending, id)
			}
		}
		if callback := value.local; callback != nil {
			for _, ref := range callback.refs {
				reference(ref.location(), ref.writable)
			}
			for _, captured := range callback.values {
				child(captured)
			}
		}
		if callback := value.remote; callback != nil {
			for _, ref := range callback.refs {
				if ref.frame != nil {
					reference(ref.location(), ref.writable)
				}
			}
			for _, captured := range callback.captures {
				child(captured)
			}
		}
	}
	for _, value := range s.values {
		collect(value)
	}
	for _, stack := range s.cleanups {
		stack.visit(func(_ string, node cleanupNode) { collect(node.call.value) })
	}
	seenHistory := make(map[*cleanupHistory]bool)
	var histories []*cleanupHistory
	visitHistory := func(history *cleanupHistory) {
		if history != nil && history != before {
			histories = append(histories, history)
		}
	}
	visitHistory(s.history)
	for head := 0; head < len(histories); head++ {
		node := histories[head]
		if seenHistory[node] {
			continue
		}
		seenHistory[node] = true
		if node.call != nil {
			collect(node.call.value)
		}
		for _, parent := range node.parents {
			visitHistory(parent)
		}
	}
	for head := 0; head < len(pending); head++ {
		for _, parent := range parents[pending[head]] {
			if !needed[parent] {
				needed[parent] = true
				pending = append(pending, parent)
			}
		}
	}
	if len(needed) == 0 {
		return
	}
	memo := make(map[any]argumentValue)
	var freeze func(argumentValue) argumentValue
	freeze = func(value argumentValue) argumentValue {
		id := identity(value)
		if !needed[id] {
			return value
		}
		if copy, exists := memo[id]; exists {
			copy.source, copy.callback = value.source, value.callback
			return copy
		}
		if choices := value.alternatives; choices != nil {
			copy := &argumentAlternatives{values: make([]argumentValue, len(choices.values))}
			value.alternatives = copy
			memo[id] = value
			for i, option := range choices.values {
				copy.values[i] = freeze(option)
			}
			return value
		}
		if original := value.local; original != nil {
			copy := *original
			copy.values, copy.tests, copy.refs = maps.Clone(original.values), maps.Clone(original.tests), maps.Clone(original.refs)
			value.local = &copy
			memo[id] = value
			for obj, captured := range copy.values {
				copy.values[obj] = freeze(captured)
			}
			for obj, ref := range copy.refs {
				captured := ref.read(s)
				if ref.frame == frame && !ref.writable && identity(captured) == nil {
					copy.values[obj] = captured
					delete(copy.refs, obj)
					delete(copy.tests, obj)
					if captured.test != nil {
						copy.tests[obj] = *captured.test
					}
				}
			}
		}
		if original := value.remote; original != nil {
			copy := *original
			copy.captures, copy.refs = append([]argumentValue{}, original.captures...), append([]valueReference[int]{}, original.refs...)
			value.remote = &copy
			memo[id] = value
			for i, captured := range copy.captures {
				copy.captures[i] = freeze(captured)
			}
			for i, ref := range copy.refs {
				if ref.frame == nil {
					continue
				}
				captured := ref.read(s)
				if ref.frame == frame && !ref.writable && identity(captured) == nil {
					copy.captures[i] = captured
					copy.refs[i] = valueReference[int]{}
				}
			}
		}
		return value
	}
	registrations := make(map[*cleanupRegistration]*cleanupRegistration)
	freezeRegistration := func(call *cleanupRegistration) *cleanupRegistration {
		if call == nil {
			return nil
		}
		if result := registrations[call]; result != nil {
			return result
		}
		value := freeze(call.value)
		if value == call.value {
			registrations[call] = call
			return call
		}
		copy := *call
		copy.value = value
		hash := sha256.Sum256([]byte(call.id + "/" + value.key(s)))
		copy.id = hex.EncodeToString(hash[:])
		registrations[call] = &copy
		return &copy
	}
	for location, value := range s.values {
		s.values[location] = freeze(value)
	}
	for owner, stack := range s.cleanups {
		renames := make(map[string]string)
		result := emptyCleanupStack()
		result.heads = make(map[string]bool)
		stack.visit(func(id string, node cleanupNode) {
			call := freezeRegistration(node.call)
			renames[id] = call.id
			node.call = call
			result.nodes[id] = node
		})
		rename := func(id string) string {
			if id == "" {
				return ""
			}
			return renames[id]
		}
		nodes := make(map[string]cleanupNode)
		for id, node := range result.nodes {
			node.previous = make(map[string]bool)
			for previous := range stack.nodes[id].previous {
				node.previous[rename(previous)] = true
			}
			nodes[rename(id)] = node
		}
		result.nodes = nodes
		for head := range stack.heads {
			result.heads[rename(head)] = true
		}
		s.cleanups[owner] = result
	}
	historyMemo := make(map[*cleanupHistory]*cleanupHistory)
	var freezeHistory func(*cleanupHistory) *cleanupHistory
	freezeHistory = func(node *cleanupHistory) *cleanupHistory {
		if node == nil || node == before {
			return node
		}
		if result, exists := historyMemo[node]; exists {
			return result
		}
		call := freezeRegistration(node.call)
		changed := call != node.call
		parents := make([]*cleanupHistory, len(node.parents))
		for i, parent := range node.parents {
			parents[i] = freezeHistory(parent)
			changed = changed || parents[i] != parent
		}
		result := node
		if changed {
			result = &cleanupHistory{owner: node.owner, call: call, parents: parents}
		}
		historyMemo[node] = result
		return result
	}
	s.history = freezeHistory(s.history)
}
