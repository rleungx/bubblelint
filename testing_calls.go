package bubblelint

import "go/ast"

// Direct calls and imported protocols share testing method ownership and
// callback scheduling, including receivers with several possible identities.
func (c *checker) testingCall(name string, receiver argumentValue, args []argumentValue, s state, site ast.Node, invoke func(argumentValue, state, *testContext)) {
	withArgument(receiver, s, func(value argumentValue, path state) {
		context := value.test
		if context != nil && context.synctest && (name == "Run" || name == "Parallel" || name == "Deadline") {
			call, _ := site.(*ast.CallExpr)
			c.report(site, "ST003", "testing.T."+name+" must not be called on the *testing.T provided by synctest.Test", c.parallelFixes[call]...)
		}
		index, newOwner := testingCallback(name)
		if index < 0 || index >= len(args) {
			return
		}
		path.async, path.suppressSleep = false, false
		if newOwner {
			invoke(args[index], path, c.ownedTest(site.Pos(), path.bubble, false, path.bubbleID))
		} else if context != nil {
			path.bubble, path.bubbleID = context.bubble, context.bubbleID
			callbackSite := site
			if args[index].source != nil {
				callbackSite = args[index].source
			}
			c.registerCleanup(context, args[index], path, callbackSite)
		}
	})
}
