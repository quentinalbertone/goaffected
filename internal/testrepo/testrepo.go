// Package testrepo builds throwaway git repositories for tests.
package testrepo

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitEnv isolates test git commands from the user's configuration
// (commit signing, hooks, default branch name, ...).
var gitEnv = []string{
	"GIT_CONFIG_GLOBAL=" + os.DevNull,
	"GIT_CONFIG_NOSYSTEM=1",
	"GIT_AUTHOR_NAME=test",
	"GIT_AUTHOR_EMAIL=test@example.com",
	"GIT_COMMITTER_NAME=test",
	"GIT_COMMITTER_EMAIL=test@example.com",
}

// New creates a repository on branch main in a temporary directory, writes
// files (path relative to the root -> content) and commits them.
func New(t testing.TB, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	// Resolve symlinks (e.g. /tmp on macOS) so paths match git's output.
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	Git(t, root, "init", "-q", "-b", "main")
	Write(t, root, files)
	Commit(t, root, "initial")
	return root
}

// Write creates or overwrites files under root.
func Write(t testing.TB, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Commit stages everything and commits it.
func Commit(t testing.TB, root, msg string) {
	t.Helper()
	Git(t, root, "add", "-A")
	Git(t, root, "commit", "-q", "--allow-empty", "-m", msg)
}

// Git runs a git command in dir and returns its trimmed output.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), gitEnv...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}
