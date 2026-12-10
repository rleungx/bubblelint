# Analysis coverage

bubblelint checks reachable test paths for synctest misuse. This document covers
the entry points, runner protocols, and analysis limits behind ST001 through
ST004. For migration suggestions, see [Migration checks](migration.md).

## Test entry points

Misuse entry points include tests, benchmarks, fuzz targets, `TestMain`, and
examples that `go test` executes. Benchmark subtests and fuzz callbacks use the
same callback ownership rules as ordinary tests. Migration checks continue to
use ordinary test boundaries.

## Test suites

### Testify

Misuse checks also follow concrete test suites registered through
`github.com/stretchr/testify/suite.Run`, including their test methods, lifecycle
hooks, local helpers, and `Suite.Run` callbacks. Unregistered suites and
unresolved interface implementations are not treated as test entry points.
Suite-level hooks retain the supplied T; individual tests and subtests receive
their own T. Subtest hooks are followed only through reachable `Suite.Run`
calls. Explicit `SetT` calls leave `suite.T()` ownership unknown. Suite setup
and shared receiver state are not independent migration boundaries, so migration
checks do not propose moving entire suite methods into bubbles.

### Reflected runners

Misuse checks also follow `grpctest.RunSubTests` from
`google.golang.org/grpc/internal/grpctest`. Only concrete suites registered on
reachable test paths are analyzed. The runner creates a child T for each
`Test*(*testing.T)` method, calls `Setup(t)`, and registers `Teardown(t)` as the
child's first cleanup. Setup and test cleanups therefore run before teardown.
Promoted methods use their defining package's helper summaries when available.
Suite methods remain outside automatic migration boundaries.

Other runners implementing this same protocol can be configured by their full
package path and function name:

```sh
bubblelint -test-runners=example.com/project/testutil.Run ./...
```

The runner must be a package function with two arguments, `(*testing.T, suite)`,
and no results. It must discover exported methods with the `Test` prefix and
signature `func(*testing.T)`, run each in `t.Run`, and invoke optional
`Setup(*testing.T)` and `Teardown(*testing.T)` hooks in the order above. This
setting declares the runner's behavior; it does not infer arbitrary reflection
protocols. The list replaces the built-in grpctest runner. Use `-test-runners=`
to disable these models. The corresponding API option is `Options.TestRunners`;
golangci-lint accepts `test-runners: [example.com/project/testutil.Run]`.
Testify support is independent of this setting.

The suite's concrete type must be visible at the registration call. Unresolved
interface values, runners forwarded through function parameters, and runner
calls inside imported helper summaries are not covered by this model. Shared
receiver fields are not tracked between methods or hooks. A scan without
findings does not prove those paths are safe.

## Values and control flow

Misuse checks pass bounded scalar values, known callbacks, collection headers,
and `*testing.T` ownership through helpers. Local checking and exported
`go/analysis` facts share control-flow construction, branch predicates and Go
assignment semantics. This includes parallel assignments, zero declarations,
boolean/numeric conversions, integer-width overflow, short-circuit evaluation,
constant switch cases, variadic packing and zero/one-element ranges. Slice
length and nil collection headers do not imply knowledge of mutable elements.
Generic conversions use the actual type arguments, including forwarded generic
calls, instantiated function values and generic receiver methods.

Expressions retain their evaluated effects independently of their known values.
Constant expressions and unsafe size/offset operands are not evaluated. Mutable
closure captures refer to cells in a path-local store. Synchronous captured
writes affect later conditions without changing a sibling branch's values. When
helper returns merge, possible callback and testing-owner identities stay
distinct so a later indirect call checks every known target. Deferred function
values and arguments are captured at registration; closure captures read their
cells when invoked. Concurrent writers invalidate the parent's knowledge, and
concurrent callbacks cannot assume a mutable capture still has its
registration-time value.

## Resource isolation

ST004 reports operations on channels, timers and tickers created in a different
synctest bubble. It covers channel sends, receives, `select` cases, `close` and
channel ranges, as well as Timer/Ticker `Stop` and `Reset`. These restrictions
come from [synctest's resource ownership rules](https://pkg.go.dev/testing/synctest).

The analyzer recognizes `make(chan ...)`, `time.After`, `time.Tick`,
`time.NewTimer`, `time.NewTicker` and `time.AfterFunc`. For `Tick` and `NewTicker`,
it requires a known positive duration. Channel aliases and direction conversions
preserve ownership. Supported local and imported helpers, deferred calls and
testing cleanup callbacks use the execution bubble of the operation, which can
differ from the bubble where a callback was registered. Resources created
outside bubbles are not reported by this rule.

Ownership is bounded by static bubble call sites. Repeated executions of one
site may share an identity, so crossings between those executions can be missed.
Arbitrary factory return values, mutable fields, container elements, package
variables and pointer escapes are not generally tracked. A timer's `C` field is
writable: only direct projections such as `time.NewTimer(d).C` preserve channel
ownership; reading `timer.C` later does not. Unknown ownership and mixed
known/unknown values are skipped. ST004 does not currently check WaitGroup or
Cond ownership, concurrent `synctest.Wait` calls, or virtual-time deadlocks.
Operations whose operands change ownership during argument evaluation are also
skipped: Go leaves the order of some variable reads and function calls
[unspecified](https://go.dev/ref/spec#Order_of_evaluation).

## Cleanup and termination

`Cleanup` callbacks belong to the receiver's testing owner and run in LIFO order
when that owner completes. The T supplied by `synctest.Test` finishes its
cleanup inside the bubble. Callback captures remain live until execution,
including captures retained after a helper returns. Deferred calls run on
reachable returns, panics and `Goexit`; process exit skips them and pending
cleanup. Known helper termination and direct deferred recovery preserve these
distinctions. Infinite or nil-channel ranges do not invent a return.

## Imported helpers and analysis limits

Operations inside imported helpers are reported at their importing call.
Callbacks originating in the current package retain their reference location.
These summaries do not require enabling migration checks. Dynamic dispatch,
address escapes, recursive callback construction and unmodeled effects can leave
paths unresolved. Facts and evaluation have finite budgets; local flow also
bounds value contexts rather than unrolling loops indefinitely. Local flow and
imported helper execution use the same cycle-header widening: changing
numeric/string values and collection sizes become unknown, while boolean
branches, callback identities and testing ownership stay distinct. This avoids
dropping a reachable suffix just because a counted loop exceeds the state
budget. Losing numeric correlations can still produce conservative diagnostics
on paths that require relational reasoning. The absence of diagnostics does not
establish that every execution is valid.

## Diagnostic locations

Related information also lists the possible `Test*` entry points for each
diagnostic. One helper location can belong to several tests, and one test can
have several locations. Diagnostic counts therefore do not count tests or
runtime subtest invocations. Entry attribution follows the static call graph; it
does not establish that each path executes for a particular argument.

[Back to README](../README.md)
