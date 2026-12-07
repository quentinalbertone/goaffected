# goaffected in CI: GitHub Actions

Workflows that test only the packages a change affects. For what `goaffected` selects and how to configure it, see the [README](../README.md).

## Checklist

- **Full history**: `actions/checkout` with `fetch-depth: 0`. The default shallow clone (1 commit) has no merge-base with the base branch, and `goaffected` exits 1.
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
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v5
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
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - uses: actions/setup-go@v5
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
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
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
