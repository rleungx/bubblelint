# bubblelint

A linter for Go tests using `testing/synctest`. Find incorrect synctest calls
and tests that could use virtual time.

## Get started

Requires Go 1.26 or newer. Use a newer toolchain if your project requires it.

```sh
go install github.com/rleungx/bubblelint/cmd/bubblelint@main
```

Run in your project's module directory:

```sh
bubblelint ./...
```

## Example

`synctest.Wait` needs to run inside `synctest.Test`. This test gets a warning:

```go
func TestWorker(t *testing.T) {
    synctest.Wait() // ST001: called outside a synctest bubble.
}
```

Move the call into `synctest.Test`:

```go
func TestWorker(t *testing.T) {
    synctest.Test(t, func(t *testing.T) {
        synctest.Wait()
    })
}
```

## Checks

ST001–ST003 run by default. ST100 and ST101 suggest constrained migrations;
ST102 identifies cases for manual review:

| Code | What it finds |
| --- | --- |
| ST001 | `synctest.Wait` or Go 1.27+ `synctest.Sleep` called outside a bubble. |
| ST002 | A synctest bubble started inside another bubble. |
| ST003 | `Run`, `Parallel`, or `Deadline` called on the `*testing.T` provided by `synctest.Test`. |
| ST100 | Sleeps used after starting asynchronous work. |
| ST101 | Timeout-based channel checks with verified finite, local producers. |
| ST102 | Timeout-based completion or readiness checks with a local worker. The worker and its dependencies must be reviewed. |

Misuse checks also follow concrete test suites registered through
`github.com/stretchr/testify/suite.Run`, including their test methods,
lifecycle hooks, local helpers, and `Suite.Run` callbacks. Unregistered suites
and unresolved interface implementations are not treated as test entry points.
Suite-level hooks retain the supplied T; individual tests and subtests receive
their own T. Subtest hooks are followed only through reachable `Suite.Run` calls.
Explicit `SetT` calls leave `suite.T()` ownership unknown. Suite setup and shared
receiver state are not independent migration boundaries, so migration checks do
not propose moving entire suite methods into bubbles.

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

Misuse entry points include tests, benchmarks, fuzz targets, `TestMain`, and
examples that `go test` executes. Benchmark subtests and fuzz callbacks use the
same callback ownership rules as ordinary tests. Migration checks continue to
use ordinary test boundaries.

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
writes affect later conditions without changing a sibling branch's values.
When helper returns merge, possible callback and testing-owner identities stay
distinct so a later indirect call checks every known target.
Deferred function values and arguments are captured at registration; closure
captures read their cells when invoked. Concurrent writers invalidate the
parent's knowledge, and concurrent callbacks cannot assume a mutable capture
still has its registration-time value.

`Cleanup` callbacks belong to the receiver's testing owner and run in LIFO order
when that owner completes. The T supplied by `synctest.Test` finishes its cleanup
inside the bubble. Callback captures remain live until execution, including
captures retained after a helper returns. Deferred calls run on reachable
returns, panics and `Goexit`; process exit skips them and pending cleanup.
Known helper termination and direct deferred recovery preserve these distinctions.
Infinite or nil-channel ranges do not invent a return.

Operations inside imported helpers are reported at their importing call.
Callbacks originating in the current package retain their reference location.
These summaries do not require enabling migration checks. Dynamic dispatch,
address escapes, recursive callback construction and unmodeled
effects can leave paths unresolved. Facts and evaluation have finite budgets;
local flow also bounds value contexts rather than unrolling loops indefinitely.
Local flow and imported helper execution use the same cycle-header widening:
changing numeric/string values and collection sizes become unknown, while
boolean branches, callback identities and testing ownership stay distinct.
This avoids dropping a reachable suffix just because a counted loop exceeds
the state budget. Losing numeric correlations can still produce conservative
diagnostics on paths that require relational reasoning.
The absence of diagnostics does not establish that every execution is valid.

Choose individual checks, or start with all checks and exclude some:

```sh
bubblelint -checks=ST003 ./...
bubblelint -checks=ST100,ST101 ./...
bubblelint -checks=ST102 ./...
bubblelint -checks=all,-ST101 ./...
```

Entries apply from left to right. Use `-checks=` to disable every check.
ST100 and ST101 suggest tests that may benefit from synctest; review how
virtual time affects their assertions and cleanup.
ST102 checks two local patterns after applying the migration barriers below:
a timeout waiting for a worker that calls a timer-using helper, or a timeout
waiting on a local channel before receiving the worker's result or completion
signal. The worker can
signal by closing a channel or sending a result of any type. Immutable channel
aliases and locally initialized struct fields refer to the same channel.
For readiness checks, local assignments must connect the observed channel to
an object or value the worker can access. That connection does not prove that
the worker produces the signal.

ST102 follows reachable statements and checks that the timeout branch reports
a test failure. Negative assertions that expect the timer to fire are skipped.
It currently handles one inline worker followed by a select in a test, subtest,
or local test helper; more complex worker and control-flow patterns can be
missed. Protocols covered by ST101 do not also receive ST102 diagnostics.

ST102 can propose wrapping the statements after a contiguous prefix of deferred
calls, leaving those defers in the outer test. Their callee and arguments must
not execute code or create resources during evaluation. Diagnostics identify
the proposed scope and each outer defer. Setup, later defers, and cleanup
registered inside that scope still participate in its effect checks. This is a
manual migration boundary; ST100, ST101, and automatic fixes continue to use the
full original test boundary.

ST102 skips unknown calls, clock reads, synchronization primitives whose
lifecycle is not modeled, shared package variables, recursive helpers, and
unbounded loops. Its observed and completion channels must be created inside
the proposed test or subtest boundary. It never offers an automatic fix:
signal origin, assertion semantics, and cleanup still need review. A reachable
timer call in a helper does not establish that every execution path reaches it.
Assertions that depend on distinct timestamps may also need an explicit
virtual-time advance to keep testing the intended ordering.

All migration checks withhold suggestions when visible network operations,
mutex lock calls, unresolved interface or function-value calls, or
`runtime.SetFinalizer`/`runtime.AddCleanup` registrations are reachable through
local helpers or callbacks. Starting another synctest bubble within the proposed
scope also blocks a suggestion, since the resulting bubbles would be nested.
Calls without an available body also block
suggestions unless the operation has an explicit standard-library model or an
available effect summary from its package.
This includes opaque calls during setup and cleanup within the proposed scope,
and function values returned by external factories. Formatting arguments with unmodeled methods
also block suggestions because formatting may execute user-defined code.
Unknown behavior is never treated as safe. Effects propagate back to callers,
including through recursive helpers, and suppression is inherited by callees.
Standard library dependencies use public API models; unmodeled operations remain
opaque. Their internal implementations do not supply migration summaries.
Unused closures and statically unreachable branches do not suppress suggestions.
An interface with a statically known concrete receiver remains eligible. Function
values in fields or containers that cannot be resolved are treated as unknown.
Immutable function results are followed through local factories with one return
site; results from external factories remain unknown.
Clock reads propagate through synchronous local helpers. Clock-polling cycles
without a guaranteed positive sleep are also withheld:
a busy goroutine prevents virtual time from advancing. Conditional sleeps and
`Sleep(0)` do not establish that guarantee. Finite ranges over integers, strings,
arrays, and slices do not establish a polling cycle by themselves; nested
unbounded loops and restarting gotos still can.

ST101 uses the bounded producer protocol described under Automatic fixes,
including inside subtests and local helpers. Diagnostic eligibility is independent
of whether the source can be edited automatically. A `select` with `time.After`
alone is not enough: its timeout could be a wall-clock
watchdog for a computation that never blocks, preventing virtual time from
advancing. Unknown producers, producers implemented by helpers, and more complex
protocols are skipped. A direct `t.Helper()` call does not prevent recognition.

This analysis deliberately trades coverage for fewer misleading suggestions.
General effect summaries combine branches whose conditions are unknown.
Bounded decision summaries can specialize simple helpers using their actual
arguments and receiver values. Calls into other
packages without modeled behavior or usable summaries suppress suggestions.
A missing diagnostic can therefore mean that the analysis lacks evidence,
rather than that the
test cannot be migrated. Remaining sleep suggestions need review for bubble
compatibility.

### Explain withheld candidates

For a migration audit, include explanations alongside the selected checks:

```sh
bubblelint -checks=ST100,ST101,ST102 -explain-migration ./...
bubblelint -checks=ST102 -explain-migration -json ./...
```

The `migration` diagnostic category distinguishes two outcomes:

| Outcome | Meaning |
| --- | --- |
| `migration blocked` | A required path contains an external dependency or an API incompatible with the proposed bubble, such as network I/O or `t.Parallel`. |
| `migration unproven` | Analysis lacks evidence, for example an unresolved interface target, unmodeled callback, mutex progress, or clock-dependent assertions. |

Each explanation includes a witness call chain. JSON output includes related
source locations for the available evidence. Explanations never offer fixes;
they also produce a nonzero exit status in the CLI's text mode. They currently
cover a direct worker followed by a completion/readiness timeout or a sleep,
and do not enumerate every possible migration boundary.

Function summaries propagate through local and imported helpers using
`go/analysis` facts. A timer-only helper can remain eligible across package
boundaries, while a wrapper around network I/O retains that effect. Immutable
interface values with known concrete receivers use the concrete method's
summary. Decision summaries retain boolean and nil conditions, short-circuit
expressions, early returns, and calls to known function or literal callbacks.
Immutable local bindings and comma-ok type assertions in `if` initializers also
retain their values. Concrete interface types travel through constructor
results and object fields. Interface matching uses Go type identity and method
signatures, including package identity for unexported methods. Unknown arguments
remain unknown without discarding independent receiver type information.
Decision summaries also follow fields of single-use local object literals and
simple factory returns. Field writes, aliases, or escape invalidate that field knowledge.
Callbacks registered through modeled APIs such as `t.Cleanup` retain their
effects. Unsupported bodies and analysis work limits use the conservative
effect summary; they never establish eligibility by dropping a path.
An early return on an unknown path prevents the final return from establishing
the result's value or concrete interface type. Unsupported type descriptions,
unavailable method facts, and promoted receivers without a public operation
model remain unproven. Formatting through a resolved interface still checks for
user-defined `String` and `Error` methods. Nil pointers stored in interfaces stay
distinct from nil interfaces. Interface equality preserves dynamic type identity,
and taking a field address does not turn that address into the field's value.
Generic functions retain their ordinary effect summaries: these decision facts
do not yet carry type-argument environments.
Generated functions supply the same effect and decision summaries as handwritten
code, while diagnostics in generated files remain suppressed.

For tests with local workers, an SSA refinement also follows fresh allocations,
field aliases, concrete interface receivers, and public `sync/atomic` load/store
contracts. A field has a known value only when it has no writes or one write
that dominates the read, including writes completed before a worker starts.
Escapes, multiple writes, and writes after worker launch leave the value unknown.
Escape propagation uses a separate graph of possible references through fields,
loads, stores, interfaces, and closure captures. Cycles and overwritten reference
fields retain every possible alias, even when their current value is unknown.
Unknown targets remain in the graph; a write establishes a value only when its
address has exactly one target and no unknown alternatives.
The graph also indexes possible writes, so checking a field does not recursively
resolve every store's address again. If a discovered call target becomes unknown,
its inputs escape and its conservative effects remain; independent state proofs
can still be used.
Public atomic updates have no external blocking effect. Updates whose stored or
returned values are not modeled invalidate their input value facts; a branch
depending on those values remains unknown. Raw atomic loads and stores share the
ordinary memory cell, including initialization before a worker starts.

`sync.Pool.Put` has no external blocking effect and does not invoke stored
functions or the pool's `New` callback. Stored values escape: their fields can no
longer justify excluding a branch. `Pool.Get` remains unproven because it may
invoke `New`; the analysis does not assume it returns a previously stored value.

Concrete interface methods use their package's effect summaries. Promoted methods
use SSA's receiver adjustments rather than assuming that the embedded receiver
matches the outer object. Referenced method facts are cached during their owning
analysis pass; decision payloads are decoded only when a caller needs them.

This refinement does not simulate scheduling or unroll loops. Recursive call
edges and call-context limits invalidate the callee's inputs and retain its
conservative effects. Loops and unmodeled callback registrations retain their
caller's summary without discarding independent state proofs elsewhere in the
test. Related source locations record excluded branches and explain when a
function summary or an analysis work limit prevented refinement.

When refining a test, inline subtests are analyzed as separate proposed bubbles. Their parent
captures remain unknown: an object, channel, or `testing.T.Context` from the
parent cannot establish ownership inside the subtest's bubble. Suggestions for
a subtest concern its callback body, leaving the outer `t.Run` outside the bubble.

Remaining effects on conditional paths are reported as unproven: a network path may be
unreachable for particular arguments. Clearing a finalizer with
`runtime.SetFinalizer(value, nil)` does not register an outside callback. Unknown
calls remain unknown, and successful trial runs do not change that assessment.

For golangci-lint, set `explain-migration: true` alongside `checks` in the
custom linter settings to include the same audit diagnostics.
The plugin includes evidence in each diagnostic's message so automatic fixes and
exclusions apply to the whole issue.

Related information also lists the possible `Test*` entry points for each
diagnostic. One helper location can belong to several tests, and one test can
have several locations. Diagnostic counts therefore do not count tests or
runtime subtest invocations. Entry attribution follows the static call graph;
it does not establish that each path executes for a particular argument.

## Automatic fixes

Preview supported fixes without changing files:

```sh
bubblelint -checks=all -fix -diff ./...
```

Apply supported fixes, check for remaining findings, and run your tests:

```sh
bubblelint -checks=all -fix ./...
bubblelint -checks=all ./...
go test ./...
```

This removes unsupported `t.Parallel()` statements directly inside inline
`synctest.Test` callbacks and migrates eligible concurrent tests to synctest.

Migration fixes cover simple tests whose goroutines finish by closing or sending
to local channels:

- **ST100:** the test receives every result before checking assertions.
- **ST101:** a two-case `select` waits for the final worker or a constant
  `time.After` timeout. The worker must be guaranteed to signal before the timeout.
  A local worker may close its result channel as its final statement or with
  `defer close(ch)` before a sequence of constant-duration sleeps.

The fix adds the import and wraps the test body. Existing `Sleep` calls,
`select` branches, timeout values, and assertions stay intact; time advances
virtually inside the test.

The bounded protocol also accepts common `testify/assert` and `testify/require`
assertions with primitive or nil operands, including assertions constructed by
an immutable local `assert.New(t)` or `require.New(t)` binding. Custom value
types, callbacks, polling assertions, and assertion helpers with known external
effects remain outside that protocol.

Some tests with helpers, shared state, or more complex control flow can still
receive ST100 suggestions without a fix. ST101 skips tests outside its verified
protocol. ST102 is review-only. Review the diff and run your tests after
applying fixes.

## golangci-lint

Use bubblelint with golangci-lint by building a custom binary that includes it.

<details>
<summary>Setup instructions</summary>

With `golangci-lint` installed:

```sh
git clone https://github.com/rleungx/bubblelint.git
cd bubblelint
make custom
```

Add bubblelint to your project's `.golangci.yml`. Merge these settings with
any configuration you already have:

```yaml
version: "2"
run:
  tests: true
linters:
  enable:
    - bubblelint
  settings:
    custom:
      bubblelint:
        type: module
        settings:
          checks: [all] # Optional: also enable migration suggestions.
```

Use the same rule names and exclusions in this list, such as
`checks: [all, -ST101]`. An empty list (`checks: []`) disables all checks.

Run the custom binary in your project's directory:

```sh
cd /path/to/your/project
/path/to/bubblelint/bin/golangci-lint-bubble run ./...
```

Add `--fix` to apply the same automatic fixes:

```sh
/path/to/bubblelint/bin/golangci-lint-bubble run --fix ./...
```

</details>

## License

[Apache-2.0](LICENSE).
