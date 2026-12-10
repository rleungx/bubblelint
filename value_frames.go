package bubblelint

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/types"
	"maps"
	"sort"
)

// A closure reads a mutable variable's location, not its value at creation.
// Frames identify locations and carry no mutable environment. The nonzero
// anchor makes distinct allocations distinct even for empty functions.
type valueFrame[K comparable] struct{ anchor byte }

type valueReference[K comparable] struct {
	frame    *valueFrame[K]
	key      K
	writable bool
}

func (r valueReference[K]) location() valueLocation { return valueLocation{r.frame, r.key} }

func (r valueReference[K]) read(store *valueStore) argumentValue { return store.read(r.location()) }

// A future/concurrent callback cannot assume its mutable captures still have
// their registration-time values. Weaken once at registration; fresh locals
// created when its body runs retain ordinary synchronous value semantics.
type futureKey struct {
	closure any
	depth   int
}

func futureValue(value argumentValue, depth int) argumentValue {
	return futureValueMemo(value, depth, make(map[futureKey]argumentValue))
}

// A concurrent writer invalidates the parent's knowledge too. Copying only the
// worker's captures would leave the parent reading a stale pre-launch scalar.
func concurrentValue(value argumentValue, store *valueStore) argumentValue {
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
		if callback := value.local; callback != nil && !seen[callback] {
			seen[callback] = true
			for _, reference := range callback.refs {
				captured := reference.read(store)
				if reference.writable {
					store.write(reference.location(), argumentValue{})
				}
				visit(captured, depth+1)
			}
			for _, captured := range callback.values {
				visit(captured, depth+1)
			}
		}
		if callback := value.remote; callback != nil && !seen[callback] {
			seen[callback] = true
			for _, reference := range callback.refs {
				if reference.frame == nil {
					continue
				}
				captured := reference.read(store)
				if reference.writable {
					store.write(reference.location(), argumentValue{})
				}
				visit(captured, depth+1)
			}
			for _, captured := range callback.captures {
				visit(captured, depth+1)
			}
		}
	}
	visit(value, 0)
	return futureValue(value, 0)
}

func futureValueMemo(value argumentValue, depth int, memo map[futureKey]argumentValue) argumentValue {
	if depth >= maxCallbackDepth {
		return argumentValue{}
	}
	var object any
	if value.local != nil {
		object = value.local
	} else if value.remote != nil {
		object = value.remote
	} else if value.alternatives != nil {
		object = value.alternatives
	} else {
		return value
	}
	identity := futureKey{object, depth}
	if cached, known := memo[identity]; known {
		cached.source, cached.callback = value.source, value.callback
		return cached
	}
	if len(memo) >= 256 {
		return argumentValue{}
	}
	if choices := value.alternatives; choices != nil {
		copy := &argumentAlternatives{values: make([]argumentValue, len(choices.values))}
		value.alternatives = copy
		memo[identity] = value
		for i, option := range choices.values {
			copy.values[i] = futureValueMemo(option, depth, memo)
		}
		return value
	}
	if value.local != nil {
		original := value.local
		copy := *original
		copy.values, copy.tests = maps.Clone(copy.values), maps.Clone(copy.tests)
		for obj := range copy.refs {
			copy.values[obj] = argumentValue{}
			delete(copy.tests, obj)
		}
		copy.refs = nil
		value.local = &copy
		memo[identity] = value
		for obj, captured := range copy.values {
			copy.values[obj] = futureValueMemo(captured, depth+1, memo)
		}
	}
	if value.remote != nil {
		original := value.remote
		copy := *original
		copy.captures = append([]argumentValue{}, copy.captures...)
		copy.refs = nil
		value.remote = &copy
		memo[identity] = value
		for i, captured := range copy.captures {
			if i < len(original.refs) && original.refs[i].frame != nil {
				copy.captures[i] = argumentValue{}
			} else {
				copy.captures[i] = futureValueMemo(captured, depth+1, memo)
			}
		}
	}
	return value
}

type dependencyContext struct {
	seen      map[any]bool
	memo      map[dependencyKey]string
	left      int
	store     *valueStore
	locations bool
}
type dependencyKey struct {
	closure any
	depth   int
}

func valueDependencies(value argumentValue, depth int, ctx *dependencyContext) string {
	seen := ctx.seen
	var object any
	if value.local != nil {
		object = value.local
	} else if value.remote != nil {
		object = value.remote
	} else if value.alternatives != nil {
		object = value.alternatives
	}
	identity := dependencyKey{object, depth}
	if result, known := ctx.memo[identity]; known {
		return result
	}
	ctx.left--
	if ctx.left < 0 {
		return "budget"
	}

	if depth >= maxCallbackDepth {
		return "depth"
	}
	if choices := value.alternatives; choices != nil {
		if seen[choices] {
			return "cycle"
		}
		seen[choices] = true
		defer delete(seen, choices)
		keys := make([]string, 0, len(choices.values))
		for _, option := range choices.values {
			keys = append(keys, option.keyAt(depth, ctx))
		}
		sort.Strings(keys)
		hash := sha256.New()
		for _, key := range keys {
			fmt.Fprintln(hash, key)
		}
		result := hex.EncodeToString(hash.Sum(nil))
		ctx.memo[identity] = result
		return result
	}
	if closure := value.local; closure != nil {
		if seen[closure] {
			return "cycle"
		}
		seen[closure] = true
		defer delete(seen, closure)
		var objects []types.Object
		for obj := range closure.values {
			objects = append(objects, obj)
		}
		sort.Slice(objects, func(i, j int) bool { return objects[i].Pos() < objects[j].Pos() })
		key := sha256.New()
		fmt.Fprintln(key, closure.key)
		for _, obj := range objects {
			captured := closure.values[obj]
			if reference, ok := closure.refs[obj]; ok {
				if ctx.locations {
					fmt.Fprintln(key, reference.location().identity())
					continue
				}
				captured = reference.read(ctx.store)
				fmt.Fprintf(key, "@%d", obj.Pos())
				if reference.writable {
					fmt.Fprintf(key, "/%p", reference.frame)
				}
			}
			fmt.Fprintln(key, captured.keyAt(depth+1, ctx))
		}
		result := hex.EncodeToString(key.Sum(nil))
		ctx.memo[identity] = result
		return result
	}
	if closure := value.remote; closure != nil {
		if seen[closure] {
			return "cycle"
		}
		seen[closure] = true
		defer delete(seen, closure)
		key := sha256.New()
		fmt.Fprintln(key, closure.key)
		for i, captured := range closure.captures {
			if i < len(closure.refs) && closure.refs[i].frame != nil {
				reference := closure.refs[i]
				if ctx.locations {
					fmt.Fprintln(key, reference.location().identity())
					continue
				}
				captured = reference.read(ctx.store)
				fmt.Fprintf(key, "@%d", reference.key)
				if reference.writable {
					fmt.Fprintf(key, "/%p", reference.frame)
				}
			}
			fmt.Fprintln(key, captured.keyAt(depth+1, ctx))
		}
		result := hex.EncodeToString(key.Sum(nil))
		ctx.memo[identity] = result
		return result
	}
	return ""
}
