package git

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quentinalbertone/goaffected/internal/testrepo"
)

// baseRepo: main has a/a.go, b/b.go, c/c.go, .gitignore; then branch feature.
func baseRepo(t *testing.T) string {
	t.Helper()
	root := testrepo.New(t, map[string]string{
		"a/a.go":     "package a\n",
		"b/b.go":     "package b\n",
		"c/c.go":     "package c\n",
		".gitignore": "*.log\n",
	})
	testrepo.Git(t, root, "switch", "-q", "-c", "feature")
	return root
}

func changed(t *testing.T, dir, base string) []string {
	t.Helper()
	ctx := context.Background()
	root, err := RepoRoot(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := ChangedFiles(ctx, root, base)
	if err != nil {
		t.Fatal(err)
	}
	// Relative paths make the assertions readable.
	rel := make([]string, len(files))
	for i, f := range files {
		r, err := filepath.Rel(root, f)
		if err != nil {
			t.Fatal(err)
		}
		rel[i] = filepath.ToSlash(r)
	}
	return rel
}

func assertFiles(t *testing.T, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if got == nil {
		got = []string{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("changed files = %q, want %q", got, want)
	}
}

func TestNoChanges(t *testing.T) {
	root := baseRepo(t)
	assertFiles(t, changed(t, root, "main"))
}

func TestCommittedChanges(t *testing.T) {
	root := baseRepo(t)
	testrepo.Write(t, root, map[string]string{
		"a/a.go":     "package a // changed\n",
		"d/new.go":   "package d\n",
		"weird é.md": "spaces and accents survive -z\n",
	})
	if err := os.Remove(filepath.Join(root, "c/c.go")); err != nil {
		t.Fatal(err)
	}
	testrepo.Commit(t, root, "feature work")

	assertFiles(t, changed(t, root, "main"), "a/a.go", "c/c.go", "d/new.go", "weird é.md")
}

func TestUsesMergeBase(t *testing.T) {
	root := baseRepo(t)
	testrepo.Write(t, root, map[string]string{"a/a.go": "package a // feature\n"})
	testrepo.Commit(t, root, "feature work")

	// main moves on after the branch point: its changes must not show up.
	testrepo.Git(t, root, "switch", "-q", "main")
	testrepo.Write(t, root, map[string]string{"b/b.go": "package b // main\n"})
	testrepo.Commit(t, root, "main work")
	testrepo.Git(t, root, "switch", "-q", "feature")

	assertFiles(t, changed(t, root, "main"), "a/a.go")
}

func TestUncommittedChanges(t *testing.T) {
	root := baseRepo(t)
	testrepo.Write(t, root, map[string]string{
		"a/a.go":         "package a // staged\n",
		"b/b.go":         "package b // unstaged\n",
		"e/untracked.go": "package e\n",
		"debug.log":      "ignored by .gitignore\n",
	})
	testrepo.Git(t, root, "add", "a/a.go")

	assertFiles(t, changed(t, root, "main"), "a/a.go", "b/b.go", "e/untracked.go")
}

func TestRename(t *testing.T) {
	root := baseRepo(t)
	testrepo.Git(t, root, "mv", "a/a.go", "b/moved.go")
	testrepo.Commit(t, root, "move")

	assertFiles(t, changed(t, root, "main"), "a/a.go", "b/moved.go")
}

func TestFromSubdirectory(t *testing.T) {
	root := baseRepo(t)
	testrepo.Write(t, root, map[string]string{"a/a.go": "package a // changed\n", "untracked.txt": "x\n"})

	// Paths are still relative to the repo root, not to the subdirectory.
	assertFiles(t, changed(t, filepath.Join(root, "b"), "main"), "a/a.go", "untracked.txt")
}

func TestBaseCommit(t *testing.T) {
	root := baseRepo(t)
	first := testrepo.Git(t, root, "rev-parse", "HEAD")
	testrepo.Write(t, root, map[string]string{"a/a.go": "package a // 1\n"})
	testrepo.Commit(t, root, "one")
	testrepo.Write(t, root, map[string]string{"b/b.go": "package b // 2\n"})
	testrepo.Commit(t, root, "two")

	assertFiles(t, changed(t, root, first), "a/a.go", "b/b.go")
	assertFiles(t, changed(t, root, "HEAD~1"), "b/b.go")
}

// git merge-base exits 1 without a message when there is no common
// ancestor; the error must say why and what to do.
func TestNoMergeBase(t *testing.T) {
	ctx := context.Background()

	t.Run("shallow clone, as actions/checkout does by default", func(t *testing.T) {
		origin := baseRepo(t)
		testrepo.Write(t, origin, map[string]string{"a/a.go": "package a // feature\n"})
		testrepo.Commit(t, origin, "feature work")
		clone := filepath.Join(t.TempDir(), "clone")
		// One commit per branch: feature's parent, the branch point, is missing.
		testrepo.Git(t, t.TempDir(), "clone", "-q", "--depth", "1", "--no-single-branch", "file://"+origin, clone)

		_, err := ChangedFiles(ctx, clone, "origin/main")
		if err == nil || !strings.Contains(err.Error(), "the clone is shallow") || !strings.Contains(err.Error(), "fetch-depth: 0") {
			t.Errorf("err = %v, want it to explain the shallow clone and how to fetch the history", err)
		}
	})
	t.Run("unrelated histories", func(t *testing.T) {
		root := baseRepo(t)
		testrepo.Git(t, root, "switch", "-q", "--orphan", "gh-pages")
		testrepo.Write(t, root, map[string]string{"index.html": "<h1>docs</h1>\n"})
		testrepo.Commit(t, root, "docs site")

		_, err := ChangedFiles(ctx, root, "main")
		if err == nil || !strings.Contains(err.Error(), "histories are unrelated") {
			t.Errorf("err = %v, want it to say the histories are unrelated", err)
		}
	})
}

func TestErrors(t *testing.T) {
	ctx := context.Background()
	root := baseRepo(t)
	if _, err := ChangedFiles(ctx, root, "does-not-exist"); err == nil {
		t.Error("unknown base: expected an error")
	}
	if _, err := RepoRoot(ctx, t.TempDir()); err == nil {
		t.Error("not a repository: expected an error")
	}
}
