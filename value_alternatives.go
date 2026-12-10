package bubblelint

import "sort"

// Callable and testing-owner identities have a finite set domain. A return
// join must retain each possible target: replacing two known functions with
// unknown would erase their effects at the next call.
type argumentAlternatives struct{ values []argumentValue }

func (v argumentValue) hasIdentity() bool {
	return v.resource != nil || v.local != nil || v.remote != nil || v.test != nil || v.alternatives != nil
}

func (v argumentValue) depth() int {
	if v.alternatives != nil {
		depth := 0
		for _, value := range v.alternatives.values {
			depth = max(depth, value.depth())
		}
		return depth
	}
	if v.local != nil {
		return v.local.depth
	}
	if v.remote != nil {
		return v.remote.depth
	}
	return 0
}

func joinIdentities(left, right argumentValue) argumentValue {
	values := make(map[string]argumentValue)
	var add func(argumentValue)
	add = func(value argumentValue) {
		if value.alternatives != nil {
			for _, option := range value.alternatives.values {
				add(option)
			}
			return
		}
		if !value.hasIdentity() {
			value = argumentValue{}
		}
		// Identity uses locations rather than their current contents. Distinct
		// cells may change independently after this join.
		key := value.keyAt(0, &dependencyContext{seen: make(map[any]bool), memo: make(map[dependencyKey]string), left: 256, locations: true})
		values[key] = value
	}
	add(left)
	add(right)
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	options := make([]argumentValue, 0, len(keys))
	for _, key := range keys {
		value := values[key]
		value.source, value.callback = nil, false
		options = append(options, value)
	}
	if len(options) == 1 {
		return options[0]
	}
	return argumentValue{alternatives: &argumentAlternatives{values: options}}
}

// Each alternative observes the same incoming path, and contributes its own
// effects. The joined store is committed only after all alternatives execute.
func withArgument(value argumentValue, s state, evaluate func(argumentValue, state)) {
	if value.alternatives == nil {
		evaluate(value, s)
		return
	}
	var stores []*valueStore
	for _, option := range value.alternatives.values {
		option.source, option.callback = value.source, value.callback
		path := s
		path.store = s.store.clone()
		evaluate(option, path)
		stores = append(stores, path.store)
	}
	s.store.replace(joinValueStores(stores))
}
