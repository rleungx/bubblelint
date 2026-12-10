package bubblelint

import (
	"go/ast"
	"go/types"
	"maps"
	"strings"
)

const testifySuitePath = "github.com/stretchr/testify/suite"

func testifySuiteMethod(fn *types.Func, name string) bool {
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == testifySuitePath &&
		fn.Name() == name && fn.Type().(*types.Signature).Recv() != nil
}

// suite.Run discovers methods through reflection rather than ordinary calls.
// Follow only concrete suites registered on a test call path. Their shared
// setup and receiver state do not establish an independent migration boundary.
func (c *checker) callTestifySuite(call *ast.CallExpr, s state) bool {
	fn := c.object(call.Fun)
	if fn == nil || fn.Pkg() == nil || fn.Pkg().Path() != testifySuitePath || fn.Name() != "Run" {
		return false
	}
	if fn.Type().(*types.Signature).Recv() != nil {
		_, receiver, args := c.methodCall(call)
		if len(args) != 2 {
			return true
		}
		context, known := c.testContext(receiver, s)
		if known && !c.suiteTMutable && context.synctest {
			c.report(call, "ST003", "Suite.Run calls testing.T.Run on the *testing.T provided by synctest.Test")
			return true
		}
		inner := s
		inner.async, inner.suppressMigration = false, true
		if known {
			context.bubble, context.synctest = s.bubble, false
			context.bubbleID = s.bubbleID
			context.owner = c.ownedTest(call.Pos(), s.bubble, false, s.bubbleID).owner
			inner.tests = maps.Clone(s.tests)
			if id, ok := c.resolve(receiver).(*ast.Ident); ok {
				inner.tests[c.pass.TypesInfo.ObjectOf(id)] = context
			}
			c.invokeSuiteHook(context.suite, "SetupSubTest", inner, &context)
		}
		c.callback(args[1], inner, nil)
		if known {
			c.invokeSuiteHook(context.suite, "TearDownSubTest", inner, &context)
			c.finishCleanup(context.owner, s.store)
		}
		return true
	}
	if len(call.Args) != 2 {
		return true
	}
	typ := c.pass.TypesInfo.TypeOf(c.resolve(call.Args[1]))
	if typ == nil {
		return true
	}
	tests := testifySuiteTests(typ)
	if len(tests) == 0 {
		return true
	}
	inner := s
	inner.async, inner.suppressMigration = false, true
	parent, known := c.testContext(call.Args[0], s)
	var parentContext *testContext
	if known {
		parent.suite = typ
		parentContext = &parent
	}
	// Suite-level hooks keep the supplied T, even when Run is called from
	// another bubble. Each reflected test instead receives a fresh child T.
	c.invokeSuiteHook(typ, "SetupSuite", inner, parentContext)
	if known && parent.synctest {
		c.report(call, "ST003", "suite.Run calls testing.T.Run on the *testing.T provided by synctest.Test")
	} else {
		for _, method := range tests {
			context := c.ownedTest(method.Pos(), s.bubble, false, s.bubbleID)
			context.suite = typ
			for _, hook := range []string{"SetupTest", "BeforeTest"} {
				c.invokeSuiteHook(typ, hook, inner, context)
			}
			sig := method.Type().(*types.Signature)
			if sig.Params().Len() == 0 || sig.Variadic() && sig.Params().Len() == 1 {
				c.invokeSuiteMethod(method, inner, context)
			}
			for _, hook := range []string{"AfterTest", "TearDownTest"} {
				c.invokeSuiteHook(typ, hook, inner, context)
			}
			c.finishCleanup(context.owner, s.store)
		}
	}
	for _, hook := range []string{"TearDownSuite", "HandleStats"} {
		c.invokeSuiteHook(typ, hook, inner, parentContext)
	}
	return true
}

func (c *checker) invokeSuiteHook(typ types.Type, name string, s state, context *testContext) {
	if fn := testifySuiteHook(typ, name); fn != nil {
		c.invokeSuiteMethod(fn, s, context)
	}
}

func testifySuiteTests(typ types.Type) []*types.Func {
	if typ == nil {
		return nil
	}
	methods := types.NewMethodSet(typ)
	var tests []*types.Func
	for i := 0; i < methods.Len(); i++ {
		method, ok := methods.At(i).Obj().(*types.Func)
		// Discovery is name-based. Even an invalid method signature makes
		// the runner call T.Run before reflection rejects its arguments.
		if ok && strings.HasPrefix(method.Name(), "Test") {
			tests = append(tests, method)
		}
	}
	return tests
}

func testifySuiteHook(typ types.Type, name string) *types.Func {
	if typ == nil {
		return nil
	}
	method, _, _ := types.LookupFieldOrMethod(typ, false, nil, name)
	fn, ok := method.(*types.Func)
	if !ok {
		return nil
	}
	sig := fn.Type().(*types.Signature)
	params := 0
	if name == "BeforeTest" || name == "AfterTest" || name == "HandleStats" {
		params = 2
	}
	if sig.Params().Len() != params || sig.Results().Len() != 0 {
		return nil
	}
	if params != 0 {
		if basic, ok := types.Unalias(sig.Params().At(0).Type()).(*types.Basic); !ok || basic.Kind() != types.String {
			return nil
		}
		if name != "HandleStats" {
			if basic, ok := types.Unalias(sig.Params().At(1).Type()).(*types.Basic); !ok || basic.Kind() != types.String {
				return nil
			}
		} else {
			pointer, ok := types.Unalias(sig.Params().At(1).Type()).(*types.Pointer)
			if !ok {
				return nil
			}
			named, ok := types.Unalias(pointer.Elem()).(*types.Named)
			if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != testifySuitePath || named.Obj().Name() != "SuiteInformation" {
				return nil
			}
		}
	}
	return fn
}

func (c *checker) invokeSuiteMethod(method *types.Func, s state, context *testContext) {
	fn, ok := c.functions[method.Origin()]
	if !ok {
		return
	}
	if c.suiteEntries != nil {
		c.suiteEntries[fn.body] = true
	}
	receiver := method.Origin().Type().(*types.Signature).Recv()
	s.tests = maps.Clone(s.tests)
	delete(s.tests, receiver)
	if context != nil && !c.assigned[receiver] {
		if s.tests == nil {
			s.tests = make(map[types.Object]testContext)
		}
		s.tests[receiver] = *context
	}
	c.invoke(fn, s, nil, nil)
}
