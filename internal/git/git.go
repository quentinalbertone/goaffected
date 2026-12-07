// Package git lists the files changed in a repository since a base commit or
// branch, by running the git command.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// RepoRoot returns the top-level directory of the repository containing dir.
func RepoRoot(ctx context.Context, dir string) (string, error) {
	out, err := gitCmd(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.Clean(strings.TrimSpace(string(out))), nil
}

// ChangedFiles returns the absolute paths of the files that differ between
// the merge-base of base and HEAD, and the working tree of the repository at
// root. That covers commits on the current branch, staged and unstaged
// changes, deleted files, and untracked files (ignored files excluded).
// Renames are listed as a deletion of the old path plus the new path.
//
// root must be the repository's top-level directory (see RepoRoot). The
// result is sorted and de-duplicated.
func ChangedFiles(ctx context.Context, root, base string) ([]string, error) {
	out, err := gitCmd(ctx, root, "merge-base", base, "HEAD")
	if err != nil {
		return nil, explainNoMergeBase(ctx, root, base, err)
	}
	mergeBase := strings.TrimSpace(string(out))

	// merge-base vs working tree: committed + staged + unstaged changes.
	diff, err := gitCmd(ctx, root, "diff", "--name-only", "--no-renames", "-z", mergeBase)
	if err != nil {
		return nil, err
	}
	// New files not added yet. Paths are relative to the current directory,
	// which is root.
	untracked, err := gitCmd(ctx, root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}

	var files []string
	for _, rel := range slices.Concat(splitNUL(diff), splitNUL(untracked)) {
		files = append(files, filepath.Join(root, filepath.FromSlash(rel)))
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// explainNoMergeBase turns the silent exit status 1 of git merge-base (no
// common ancestor) into an actionable error. Other errors, such as an unknown
// base, already carry git's own message and are returned as is.
func explainNoMergeBase(ctx context.Context, root, base string, err error) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		return err
	}
	out, shallowErr := gitCmd(ctx, root, "rev-parse", "--is-shallow-repository")
	if shallowErr == nil && strings.TrimSpace(string(out)) == "true" {
		return fmt.Errorf("no common ancestor between %s and HEAD: the clone is shallow, fetch the full history (git fetch --unshallow, or fetch-depth: 0 with actions/checkout)", base)
	}
	return fmt.Errorf("no common ancestor between %s and HEAD: their histories are unrelated", base)
}

// splitNUL splits the NUL-terminated output of a git command run with -z.
func splitNUL(b []byte) []string {
	var out []string
	for s := range strings.SplitSeq(string(b), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func gitCmd(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
