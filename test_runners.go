package bubblelint

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"unicode"
)

const grpcTestRunner = "google.golang.org/grpc/internal/grpctest.RunSubTests"

// testRunnerSelection names functions implementing the reflected test protocol:
// Run(t, suite) runs Test*(*testing.T) methods in child tests, calls Setup(t),
// and registers Teardown(t) as the first cleanup of each child.
// The protocol is explicit because reflection alone does not establish which
// methods execute, or which T they receive.
type testRunnerSelection struct {
	names   map[string]bool
	entries []string
	err     error
}

func newTestRunnerSelection(options *Options) *testRunnerSelection {
	entries := []string{grpcTestRunner}
	if options != nil && options.TestRunners != nil {
		entries = options.TestRunners
	}
	s := new(testRunnerSelection)
	s.err = s.set(entries)
	return s
}

func (s *testRunnerSelection) set(entries []string) error {
	names := make(map[string]bool)
	copied := make([]string, len(entries))
	for i, entry := range entries {
		entry = strings.TrimSpace(entry)
		dot := strings.LastIndexByte(entry, '.')
		valid := dot > 0 && token.IsIdentifier(entry[dot+1:]) && entry[dot+1:] != "_"
		if valid {
			for _, part := range strings.Split(entry[:dot], "/") {
				if part == "" || part == "." || part == ".." {
					valid = false
				}
				for _, r := range part {
					if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(".-_~", r) {
						valid = false
					}
				}
			}
		}
		if !valid {
			return fmt.Errorf("test-runners: invalid function %q; use an import path followed by .Function", entry)
		}
		copied[i], names[entry] = entry, true
	}
	s.entries, s.names, s.err = copied, names, nil
	return nil
}

func (s *testRunnerSelection) String() string { return strings.Join(s.entries, ",") }
func (s *testRunnerSelection) Set(value string) error {
	entries := []string{}
	if strings.TrimSpace(value) != "" {
		entries = strings.Split(value, ",")
	}
	return s.set(entries)
}

func (c *checker) callTestRunner(call *ast.CallExpr, s state) bool {
	fn := c.object(call.Fun)
	if fn == nil || fn.Pkg() == nil || !c.testRunners[fn.Pkg().Path()+"."+fn.Name()] {
		return false
	}
	sig := fn.Type().(*types.Signature)
	if sig.Recv() != nil || sig.Variadic() || sig.Results().Len() != 0 || sig.Params().Len() != 2 || !isTestingT(sig.Params().At(0).Type()) || len(call.Args) != 2 {
		return false
	}
	typ := c.pass.TypesInfo.TypeOf(c.resolveValue(call.Args[1]))
	if typ == nil {
		return true
	}
	if _, unknown := types.Unalias(typ).Underlying().(*types.Interface); unknown {
		return true
	}
	methods := types.NewMethodSet(typ)
	for i := 0; i < methods.Len(); i++ {
		method, ok := methods.At(i).Obj().(*types.Func)
		if !ok || !strings.HasPrefix(method.Name(), "Test") {
			continue
		}
		// The runner rejects an invalid method signature before calling T.Run.
		if !reflectedTestSignature(method) {
			return true
		}
		if parent, known := c.testContext(call.Args[0], s); known && parent.synctest {
			c.report(call, "ST003", "test runner calls testing.T.Run on the *testing.T provided by synctest.Test")
			return true
		}
		inner := s
		inner.async, inner.suppressMigration, inner.finishing = false, true, nil
		inner.store = s.store.clone()
		context := c.ownedTest(method.Pos(), s.bubble, false, s.bubbleID)
		if setup := reflectedTestHook(typ, "Setup"); setup != nil {
			c.invokeReflectedTest(setup, inner, context, call)
		}
		if inner.store.exit.continues() {
			c.invokeReflectedTest(method, inner, context, call)
		}
		// Teardown is registered before Setup. Later cleanups run first, even
		// when Setup or the test terminates with Fatal, Skip, or a panic.
		c.finishCleanup(context.owner, inner.store)
		if inner.store.exit&(returnsNormally|panics|goexits|exitUnknown) != 0 {
			parentExit := inner.store.exit
			inner.store.exit = returnsNormally
			if teardown := reflectedTestHook(typ, "Teardown"); teardown != nil {
				c.invokeReflectedTest(teardown, inner, context, call)
			}
			inner.store.exit = deferredExit(parentExit, inner.store.exit, false)
			c.finishCleanup(context.owner, inner.store)
		}
	}
	return true
}

func reflectedTestSignature(method *types.Func) bool {
	sig := method.Type().(*types.Signature)
	return !sig.Variadic() && sig.Params().Len() == 1 && isTestingT(sig.Params().At(0).Type()) && sig.Results().Len() == 0
}

func reflectedTestHook(typ types.Type, name string) *types.Func {
	obj, _, _ := types.LookupFieldOrMethod(typ, false, nil, name)
	method, _ := obj.(*types.Func)
	if method != nil && reflectedTestSignature(method) {
		return method
	}
	return nil
}

func (c *checker) invokeReflectedTest(method *types.Func, s state, context *testContext, site ast.Node) {
	method = method.Origin()
	args := []argumentValue{{test: context}}
	if fn, ok := c.functions[method]; ok {
		if c.suiteEntries != nil {
			c.suiteEntries[fn.body] = true
		}
		c.invokeValues(fn, s, args, nil)
		return
	}
	// Promoted methods may belong to an imported suite.
	program := c.misuseFacts[method]
	if program != nil {
		target := &misuseTarget{Package: method.Pkg().Path(), Name: method.Name(), Program: program}
		c.invokeMisuse(&misuseClosure{target: target}, s, args, nil, site)
	}
}
