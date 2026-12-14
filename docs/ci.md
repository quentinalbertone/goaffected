# goaffected in CI: GitHub Actions

Workflows that test only the packages a change affects. For what `goaffected` selects and how to configure it, see the [README](../README.md).

## Checklist

- **Full history**: `actions/checkout` with `fetch-depth: 0`. The default shallow clone (1 commit) has no merge-base with the base branch, and `goaffected` exits 1. On a large repository, see [Fetching less history](#large-repositories-fetching-less-history).
- **A remote ref as base**: CI has no local `main` branch. Use `origin/<branch>` or a commit SHA.
- **Handle empty output**: if nothing is affected, `go test $(goaffected)` becomes `go test`, which tests the current directory only.
- **Same build tags** for `goaffected` and `go test`: `go test -tags e2e $(goaffected -tags e2e)`.

## Pull requests

`goaffected` reports what the PR branch changed since it split off the target branch:

```
          A───B───C        PR branch (HEAD)
         /
D───E───F───G───H          origin/main
        ↑
    merge-base: A, B, C are analysed, not G, H
```

```yaml
on: pull_request

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      - run: go install github.com/quentinalbertone/goaffected@latest
      - name: Test affected packages
        run: |
          pkgs=$(goaffected -base "origin/${{ github.base_ref }}")
          if [ -n "$pkgs" ]; then go test $pkgs; else echo "no affected packages"; fi
```

`actions/checkout` checks out a merge commit of the PR into the target branch for `pull_request` events. Its first parent is the target branch, so the merge-base is the target branch's tip, and `goaffected` analyses exactly the PR's changes.

## Pushes to main

On main, `-base main` reports nothing: `HEAD` *is* main. Use main's commit from before the push, which GitHub gives as `github.event.before`. It covers every merge method:

| Merge method | Commits pushed | `HEAD~1` would cover |
|---|---|---|
| Squash and merge | 1 | the whole PR |
| Merge commit | 1 merge commit | the whole PR (first parent is main before the merge) |
| Rebase and merge | one per PR commit | ⚠️ only the last commit |

```yaml
on:
  push:
    branches: [main]

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      - run: go install github.com/quentinalbertone/goaffected@latest
      - name: Test affected packages
        run: |
          if ! pkgs=$(goaffected -base "${{ github.event.before }}"); then
            echo "goaffected failed: testing everything"
            go test ./...
          elif [ -n "$pkgs" ]; then
            go test $pkgs
          else
            echo "no affected packages"
          fi
```

The fallback covers the cases where `github.event.before` can't be used:
- the first push of a new branch, where it is `0000000000000000000000000000000000000000`;
- a force push, where the old commit may no longer be in the history.

It also covers a broken `.goaffected.yaml`. In every case, testing everything is the safe answer.

## Opt-in suites: conditions and PR labels

Packages gated by [conditions](../README.md#conditions) are printed only with `-with`. A pull request label can enable them, here `e2e` for a config with `conditions: {e2e: [./e2e/...]}`:

```yaml
on:
  pull_request:
    types: [opened, synchronize, reopened, labeled]   # labeled: re-run when the label is added

jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      # checkout, setup-go and go install as in Pull requests
      - name: Test affected packages
        env:
          WITH: ${{ contains(github.event.pull_request.labels.*.name, 'e2e') && 'e2e' || '' }}
        run: |
          pkgs=$(goaffected -base "origin/${{ github.base_ref }}" -with "$WITH")
          if [ -n "$pkgs" ]; then go test $pkgs; else echo "no affected packages"; fi
```

`-with ""` enables nothing, so the same command works with and without the label.

To run the gated suites once a change is merged, enable every keyword in the [Pushes to main](#pushes-to-main) workflow: `goaffected -base "${{ github.event.before }}" -with e2e,sandbox`. The [nightly full run](#safety-net-a-full-run-on-a-schedule) runs `go test ./...`, which doesn't read the config: gated packages are tested there too.

## Large repositories: fetching less history

`fetch-depth: 0` downloads the whole history, which can slow down every job on a large repository. Two lighter setups give the same answer.

### Pull requests: `fetch-depth: 2` and `-base HEAD^1`

For `pull_request` events, `HEAD` is the merge commit described in [Pull requests](#pull-requests). Its first parent, `HEAD^1`, is the target branch's tip: the same base as `origin/<target branch>`.

```
C ──┐        PR branch tip (2nd parent)
    M        HEAD: the PR merged into the target branch
H ──┘        target branch tip: HEAD^1 (1st parent)
```

`fetch-depth: 2` fetches `M` and both its parents: 3 commits, however old the branch is.

```yaml
      - uses: actions/checkout@v7
        with:
          fetch-depth: 2
      # setup-go and go install as above
      - name: Test affected packages
        run: |
          pkgs=$(goaffected -base HEAD^1)
          if [ -n "$pkgs" ]; then go test $pkgs; else echo "no affected packages"; fi
```

This only works for `pull_request` events. A push to main has no such merge commit: keep the [Pushes to main](#pushes-to-main) workflow for it.

### Any event: the whole history, without old file contents

```yaml
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
          filter: blob:none
```

`filter: blob:none` makes a partial clone: every commit and directory listing, but file contents only for the checked-out commit. Git downloads other contents when a command needs them. `goaffected` only compares file lists (`git diff --name-only`), so it never triggers such a download.

## Safety net: a full run on a schedule

`goaffected` can miss links that neither the import graph nor your triggers declare: a file read from disk at run time, or a test helper's dependency with `test_imports: direct`. Run the whole suite regularly to catch them:

```yaml
on:
  schedule:
    - cron: "0 3 * * *"   # every night at 03:00 UTC
  workflow_dispatch:

jobs:
  test-all:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      - run: go test ./...
```

## Debugging a selection

`goaffected -v` logs each stage on stderr, which ends up in the job log without changing the package list:

```yaml
      - name: Test affected packages
        run: |
          pkgs=$(goaffected -v -base "origin/${{ github.base_ref }}")
          if [ -n "$pkgs" ]; then go test $pkgs; else echo "no affected packages"; fi
```

The README's [Warnings](../README.md#warnings) section explains what each warning means.
