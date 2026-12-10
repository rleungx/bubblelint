# bubblelint

A linter for Go tests using `testing/synctest`. It finds incorrect synctest calls
and identifies tests that could use virtual time. Run it as a command-line tool
or a custom golangci-lint plugin.

## Get started

Requires Go 1.26 or newer. Use a newer toolchain if your project requires it.

```sh
go install github.com/rleungx/bubblelint/cmd/bubblelint@main
```

Run in your project's module directory:

```sh
bubblelint ./...
```

This runs the four misuse checks. Migration suggestions are opt-in.
For reproducible builds, replace `@main` with a specific commit.

## Example

`synctest.Wait` needs to run inside a bubble created by `synctest.Test`.
This test gets an ST001 diagnostic:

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

ST001 through ST004 run by default. ST100 and ST101 suggest migrations;
ST102 identifies candidates for manual review.

| Code | What it finds | Automatic fix |
| --- | --- | --- |
| ST001 | `synctest.Wait` or Go 1.27+ `synctest.Sleep` called outside a bubble. | None |
| ST002 | A synctest bubble started inside another bubble. | None |
| ST003 | `Run`, `Parallel`, or `Deadline` called on the `*testing.T` provided by `synctest.Test`. | Remove eligible `t.Parallel()` calls |
| ST004 | A channel, Timer, or Ticker created in a bubble used from outside that bubble. | None |
| ST100 | Sleeps used after starting asynchronous work. | Wrap eligible tests in `synctest.Test` |
| ST101 | Timeout-based channel checks with verified finite, local producers. | Wrap eligible tests in `synctest.Test` |
| ST102 | Timeout-based completion or readiness checks with a local worker. | Manual review only |

Choose individual checks, or start with all checks and exclude some:

```sh
bubblelint -checks=ST003 ./...
bubblelint -checks=ST100,ST101 ./...
bubblelint -checks=ST102 ./...
bubblelint -checks=all,-ST101 ./...
```

An explicit selection replaces the defaults. Entries apply from left to right;
use `-checks=` to disable every check. Migration suggestions require evidence
that the proposed bubble can contain the relevant work. Unknown dependencies
can suppress a suggestion. See [Migration checks](docs/migration.md) for the
supported patterns and their limits.

### Explain withheld candidates

Include explanations when auditing tests for migration:

```sh
bubblelint -checks=ST100,ST101,ST102 -explain-migration ./...
bubblelint -checks=ST102 -explain-migration -json ./...
```

`migration blocked` means a required path contains an external dependency or an
API incompatible with the proposed bubble. `migration unproven` means the
analysis lacks evidence. Each explanation includes a witness call chain;
JSON output also includes related source locations.

Explanations do not offer fixes and produce a nonzero exit status in CLI text
mode. They cover specific sleep and timeout patterns, rather than every possible
migration. See [explanation coverage](docs/migration.md#explain-withheld-candidates).

## Automatic fixes

Preview supported fixes without changing files:

```sh
bubblelint -checks=all -fix -diff ./...
```

Apply them, check for remaining findings, and run your tests:

```sh
bubblelint -checks=all -fix ./...
bubblelint -checks=all ./...
go test ./...
```

Fixes remove unsupported `t.Parallel()` statements directly inside eligible
inline `synctest.Test` callbacks, or wrap tests that satisfy a bounded local
channel protocol. Migration fixes preserve existing sleeps, timeout values,
select branches, and assertions; time advances virtually inside the bubble.

Some diagnostics have no fix, and ST102 always requires manual review. Review
the diff and run your tests after applying changes. See the
[fix requirements](docs/migration.md#automatic-fixes) for details.

## golangci-lint

Build a custom golangci-lint binary that includes bubblelint. The repository's
[build configuration](.custom-gcl.yml) pins golangci-lint v2.13.0.
With `golangci-lint` installed:

```sh
git clone https://github.com/rleungx/bubblelint.git
cd bubblelint
make custom
```

Merge this configuration into your project's `.golangci.yml`:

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

Run the custom binary in your project's directory:

```sh
cd /path/to/your/project
/path/to/bubblelint/bin/golangci-lint-bubble run ./...
```

Add `--fix` to apply the same automatic fixes:

```sh
/path/to/bubblelint/bin/golangci-lint-bubble run --fix ./...
```

The plugin accepts these settings under `linters.settings.custom.bubblelint.settings`:

| Setting | Default | Usage |
| --- | --- | --- |
| `checks` | `[ST001, ST002, ST003, ST004]` | Use rule names and exclusions, such as `[all, -ST101]`; `[]` disables all checks. |
| `explain-migration` | `false` | Include explanations for withheld migration candidates. |
| `test-runners` | `[google.golang.org/grpc/internal/grpctest.RunSubTests]` | Replace the reflected runner list; `[]` disables these models. |

## Test suites

Misuse checks follow concrete suites registered through
`github.com/stretchr/testify/suite.Run` and
`google.golang.org/grpc/internal/grpctest.RunSubTests`, including supported
lifecycle hooks and helpers. Unregistered suites are not test entry points.
Suite methods are not automatic migration boundaries.

Other reflected runners can be configured by their full package path and
function name:

```sh
bubblelint -test-runners=example.com/project/testutil.Run ./...
```

A runner must accept `(*testing.T, suite)`, return no results, and run exported
`Test*(*testing.T)` methods in child tests. It must register optional teardown as
the child's first cleanup, then call optional setup before the test method.
Only configure runners that follow the
[full protocol](docs/analysis.md#reflected-runners); bubblelint does not infer
arbitrary reflection behavior.

This list replaces the built-in grpctest runner. Use `-test-runners=` to disable
these models. Testify support is independent of this setting. The equivalent
Go API option is `Options.TestRunners`.

## Scope and limitations

Misuse checks start from tests, benchmarks, fuzz targets, `TestMain`, and runnable
examples. They follow local and imported helpers, known callbacks, and testing
object ownership. Migration checks use ordinary test and subtest boundaries.
Diagnostics in generated files are suppressed.

ST004 checks channel sends, receives, closes and ranges, plus Timer/Ticker
`Stop` and `Reset`, when it can establish the creating bubble. It follows local
aliases and supported helpers. Mutable fields, containers and arbitrary factory
returns can hide ownership. See [resource isolation coverage](docs/analysis.md#resource-isolation).

A scan without findings does not prove every execution is valid. Dynamic calls,
unresolved interfaces, shared mutable state, and analysis work limits can leave
paths unresolved. Migration checks also skip candidates when they cannot
establish that the relevant dependencies can run in a bubble. One diagnostic
location can be reachable from several tests, so finding counts are not test
counts.

See [Analysis coverage](docs/analysis.md) for test entry points, suite behavior,
cleanup handling, and helper analysis. See [Migration checks](docs/migration.md)
for supported protocols, exclusions, and the evidence behind suggestions.

## License

[Apache-2.0](LICENSE).
