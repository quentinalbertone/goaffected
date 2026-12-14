# goaffected

[![CI](https://github.com/quentinalbertone/goaffected/actions/workflows/ci.yml/badge.svg)](https://github.com/quentinalbertone/goaffected/actions/workflows/ci.yml)

`goaffected` lists the Go packages whose tests should run after a change, so CI can test only what a branch touched instead of `./...`.

```bash
go test $(goaffected -base origin/main)
```

It compares your branch with a git base and follows three kinds of links:

- **The import graph.** A change in a package re-tests every package that imports it, directly or not.
- **Files that belong to a package.** A YAML file next to the code, a fixture under `testdata/`, or a `//go:embed` asset counts as a change to that package.
- **Links you declare** in `.goaffected.yaml`. Use these for what the import graph can't see, such as an e2e suite that runs the binary, or a dependency bump.

Example: a shop whose checkout e2e suite runs the binary instead of importing the code. `pkg/order/order.go` changes:

```mermaid
flowchart LR
  order["pkg/order (changed)"] -->|imported by| api[pkg/api]
  api -->|imported by| shop[cmd/shop]
  money[pkg/money] -->|imported by| order
  money -->|imported by| invoice[pkg/invoice]
  order -.->|trigger in .goaffected.yaml| e2e[e2e/checkout]

  classDef changed fill:#f59e0b,color:#000
  classDef affected fill:#fde68a,color:#000
  class order changed
  class api,shop,e2e affected
```

```
$ goaffected -base origin/main
example.com/shop/cmd/shop
example.com/shop/e2e/checkout
example.com/shop/pkg/api
example.com/shop/pkg/order
```

`pkg/money` and `pkg/invoice` are not affected: `pkg/order` imports `pkg/money`, not the other way round.

It prints one import path per line on stdout, sorted, and nothing if no package is affected. Logs go to stderr.

## Install

```bash
go install github.com/quentinalbertone/goaffected@latest
```

## How it works

```
git diff <merge-base>..working tree           changed files
        │
        ▼
which package owns each file?                 pkg/order/order.go  →  pkg/order
        │
        ▼
+ importers, through the reverse import graph pkg/order  →  pkg/api  →  cmd/shop
        │
        ▼
+ packages added by triggers                  pkg/order/  ⇢  e2e/checkout
        │
        ▼
− packages gated by conditions, unless -with  e2e/checkout: printed only with -with e2e
        │
        ▼
stdout, one import path per line
```

## Usage

```bash
goaffected                                  # changes since the branch point with main
goaffected -base origin/main                # any branch, remote branch, commit or HEAD~N
goaffected -C ~/src/shop -base origin/main  # analyse another repository
go test -tags e2e $(goaffected -tags e2e)   # packages behind //go:build e2e: pass the tag to both
goaffected -with e2e,sandbox                # also print the packages gated by these conditions
goaffected -v                               # debug logs on stderr: changed files, packages, triggers
```

| Flag | Default | Description |
|---|---|---|
| `-base` | `main` | Commit or branch to compare against |
| `-C` | `.` | Repository to analyse |
| `-tags` | none | Build tags, comma-separated, passed to `go list` |
| `-config` | `.goaffected.yaml` at the repo root, if present | Config file. The path is used as given: relative to the current directory, not to `-C` |
| `-test-imports` | the config's `test_imports`, else `transitive` | How far changes travel through `_test.go` imports |
| `-with` | none | [Condition](#conditions) keywords to enable: comma-separated, repeatable |
| `-v` | off | Debug logs on stderr |

Exit codes: `0` on success (including empty output), `1` on error, `2` on a usage error (including a `-with` keyword the config doesn't define).

### What "changed" means

Your branch's commits since it split off `-base` (the merge-base), plus staged, unstaged and untracked files. Commits added to `-base` after that point are ignored. Use an up-to-date ref such as `origin/main` after `git fetch`: a stale local `main` adds other people's changes.

### ⚠️ Empty output

When nothing is affected, `go test $(goaffected)` becomes `go test`, which **tests the package in the current directory**. In scripts, check first:

```bash
pkgs=$(goaffected -base origin/main)
if [ -n "$pkgs" ]; then go test $pkgs; else echo "no affected packages"; fi

# or, with GNU xargs
goaffected -base origin/main | xargs -r go test
```

### CI

[docs/ci.md](docs/ci.md) has GitHub Actions workflows for pull requests and for pushes to main, which base to use for each, and a nightly full run as a safety net.

## Which packages are tested

A changed file belongs to package `P` only if it is directly in `P`'s directory, anywhere under `P/testdata/`, or embedded by `P` with `//go:embed`:

```
pkg/order/order.go                    →  pkg/order
pkg/order/rules.yaml                  →  pkg/order
pkg/order/testdata/cases/big.json     →  pkg/order
pkg/order/templates/mail.tmpl         →  pkg/order   (only if embedded with //go:embed)
vendor/..., .github/..., docs/...     →  no package: ignored unless a trigger matches
```

`goaffected -v` lists the files that belong to no package.

Then it depends on whether importers can see the change:

```
code change                                    test-only change
order.go, a //go:embed file                    order_test.go, testdata/..., a non-embedded rules.yaml

pkg/order ──▶ pkg/api ──▶ cmd/shop             pkg/order   (alone: importers never compile it)
```

A deleted `.go` file, or one behind a build tag (`order_windows.go`), still counts as a code change.

## Configuration

`goaffected` reads `.goaffected.yaml` at the repository root if it exists, or the file given with `-config` (then a missing file is an error). Unknown keys and invalid values stop `goaffected` with the line number, before anything is printed.

```yaml
# How far a change travels through test-only imports: transitive (default) or direct.
test_imports: transitive

triggers:
  - files: [go.mod, go.sum, vendor/]   # dependency change → test everything
    test: all
  - files: [pkg/order/]                # the checkout e2e suite runs the binary, it doesn't import pkg/order
    test: [./e2e/checkout]
  - files: [deploy/templates/]         # templates read from disk at run time
    test: [./pkg/invoice, ./e2e/...]
```

### Triggers

A trigger means: "if one of these files changed, also test these packages."

- **`files`**: paths relative to the repository root. An entry matches that file, or anything under it if it's a directory. There are no globs.
- **`test`**: `all`, or package patterns relative to the module root (`./pkg/api`, `./e2e/...`).
- **One hop.** The packages a trigger adds are not walked through the import graph:

```
pkg/order/discount.go changed

pkg/order ⇢ e2e/checkout        added by the trigger
            e2e/checkout's importers: not added
```

Triggers match **changed files**, not affected packages: a change in a dependency of `pkg/order` doesn't fire the `pkg/order/` trigger. To see which triggers fired:

```
$ goaffected -v 2>&1 | grep trigger
time=2026-12-07T10:42:13.512+01:00 level=DEBUG msg="trigger fired" config=/src/shop/.goaffected.yaml trigger=triggers[1] files=[pkg/order/discount.go] packages=[example.com/shop/e2e/checkout]
```

`triggers[N]` counts from 0 in the file.

Without a trigger, a `go.mod` or `go.sum` change only tests the package at the module root, if there is one. Add the `go.mod → all` trigger above if dependency bumps should run everything.

### Conditions

A condition gates packages behind a keyword: they are printed only when you pass the keyword with `-with`. Conditions can be used to:

- choose on purpose which tests run, without keeping the import graph in mind: a gated package stays out of the output whichever change reached it, through the graph or a trigger, until you enable its keyword;
- keep suites that are too slow or too costly for every change, such as e2e tests or tests that call a paid API, for a pull request label or the main branch ([recipes](docs/ci.md#opt-in-suites-conditions-and-pr-labels)).

```yaml
conditions:
  e2e: [./e2e/...]               # starts the binary: slow
  sandbox: [./e2e/refund]        # calls the payment provider's sandbox
```

- **Keyword**: letters, digits, `-` and `_`.
- **Patterns**: package patterns relative to the module root, like a trigger's `test`.

In the shop example, `pkg/order/order.go` changes:

```
$ goaffected -base origin/main
example.com/shop/cmd/shop
example.com/shop/pkg/api
example.com/shop/pkg/order

$ goaffected -base origin/main -with e2e
example.com/shop/cmd/shop
example.com/shop/e2e/checkout
example.com/shop/pkg/api
example.com/shop/pkg/order
```

- **Gating is the last step.** The import graph and the triggers run as usual, then gated packages are left out of the output. A gated package's importers are still tested, and a trigger that selects a gated package doesn't bypass the gate.
- **A keyword never adds a package.** It only lets affected packages through. To run a suite whatever changed, run `go test ./e2e/...`.
- **A package under several keywords needs all of them.** Above, `e2e/refund` needs `-with e2e,sandbox`: `-with e2e` alone leaves it out.
- **`-with`** takes comma-separated keywords and can be repeated: `-with e2e,sandbox` is `-with e2e -with sandbox`. A keyword the config doesn't define, or `-with` without conditions, exits with `2`.

To see which packages were left out, and the keywords they need:

```
$ goaffected -v 2>&1 | grep gated
time=2026-12-07T10:42:13.514+01:00 level=DEBUG msg="gated package left out (enable its keywords with -with)" package=example.com/shop/e2e/checkout missing=[e2e]
```

A package behind a build tag (`//go:build e2e`) is already left out unless you pass `-tags` to both `goaffected` and `go test`. A condition needs no change to the code: the config decides, and the package keeps running with a plain `go test ./...`.

### `test_imports`

A package's tests can import packages that its code doesn't, such as a test helper. These are **test imports**. With the default, `transitive`, they are followed like code imports: a package is re-tested whenever anything in its test binary changed, which is what `go test`'s cache would re-run.

That can re-test far more than expected when a test helper imports a lot. For example, take an HTTP service. `pkg/server` registers every handler, and `pkg/testserver` starts the real server for tests. Each handler's tests import `testserver`, so a change in one handler reaches every other handler through it:

```mermaid
flowchart LR
  orders["handlers/orders (changed)"] -->|imported by| server[pkg/server]
  users[handlers/users] --> server
  billing[handlers/billing] --> server
  server -->|imported by| testserver[pkg/testserver]
  testserver -.->|imported by the tests of| users
  testserver -.-> billing

  classDef changed fill:#f59e0b,color:#000
  classDef affected fill:#fde68a,color:#000
  class orders changed
  class server,testserver,users,billing affected
```

Solid arrows are code imports, dotted arrows are test imports.

With `test_imports: direct` (or `-test-imports direct`), a test import is followed only from a package whose own files changed, and only one hop. Code imports are always followed transitively:

```mermaid
flowchart LR
  orders["handlers/orders (changed)"] -->|imported by| server[pkg/server]
  users[handlers/users] --> server
  billing[handlers/billing] --> server
  server -->|imported by| testserver[pkg/testserver]
  testserver -.->|"not followed: testserver didn't change"| users
  testserver -.-> billing

  classDef changed fill:#f59e0b,color:#000
  classDef affected fill:#fde68a,color:#000
  class orders changed
  class server,testserver affected
```

| Change | `transitive` (default) | `direct` |
|---|---|---|
| `handlers/orders` | orders, server, testserver, **users, billing** | orders, server, testserver |
| `pkg/testserver` | testserver, every handler | testserver, every handler (their tests import it) |
| `pkg/server` | server, testserver, every handler | server, testserver |

The cost of `direct`: tests that use a helper whose *dependencies* changed are skipped. Above, a `pkg/server` change no longer runs the handlers' tests. Restore that link with a trigger (`files: [pkg/server/]`, `test: [./handlers/...]`), and keep a full `go test ./...` on main or nightly.

## Warnings

Warnings go to stderr, even without `-v`, and never change the package list.

| Warning | Meaning, and what to do |
|---|---|
| `changes in a nested Go module are not analysed` | A changed file is in another module (a directory with its own `go.mod`). Run `goaffected -C <that module>` for it. |
| `changed Go file is not in any loaded package` | Either its package was deleted (its importers changed too and are reported), or all its files have a build tag: pass it with `-tags`. |
| `package has errors, its imports may be incomplete` | `go list` couldn't fully load a package (syntax error, missing dependency). Its importers may be missed: check `go build ./...`. |
| `trigger pattern matches no package` | A trigger fired, but a `test` pattern selects nothing: a typo, or a package behind a build tag (`-tags`). |
| `condition pattern matches no package` | A keyword enabled with `-with` has a pattern that selects nothing: a typo, or a package behind a build tag (`-tags`). |

## Limitations

- **One Go module.** Only the module containing `-C` is analysed. Changes in a nested module are reported with a warning. Run `goaffected -C <nested module>` separately for now. That run doesn't see the parent module's changes, even if the nested module imports it through a `replace` directive.
- **Pure Go.** Changes to cgo or assembly sources (`.c`, `.h`, `.s`, ...) only re-test their own package.
- **Dependency changes are all or nothing.** `goaffected` doesn't diff `go.mod`: use the `go.mod → all` trigger above.
- **Build tags.** A package whose files all have a build tag is invisible to `go list`. Pass the tag with `-tags`; `goaffected` warns about changed `.go` files it couldn't place.
- **Run-time links.** Files read from disk at run time outside the package directory and `testdata/`, and e2e tests that run a binary, need a trigger.
- **Files embedded by tests only.** A file that only `_test.go` files embed with `//go:embed` belongs to no package, unless it is directly in the package's directory or under its `testdata/`. Changing it tests nothing: move it under `testdata/`, or add a trigger.
