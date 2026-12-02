package affected

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/quentinalbertone/goaffected/internal/config"
	"github.com/quentinalbertone/goaffected/internal/golist"
)

// Fired describes a trigger that matched at least one changed file.
type Fired struct {
	Index    int      // position in the config's triggers list (0-based)
	Files    []string // changed files that matched, relative to the repo root
	Packages []string // import paths selected by the trigger, sorted
	Unknown  []string // patterns that matched no loaded package
}

// ApplyTriggers returns the triggers that fire for the changed files (absolute
// paths), with the packages each one selects. The caller adds those packages
// to the result as is: they are not walked through the import graph.
//
// Trigger files are relative to repoRoot; package patterns are relative to
// modRoot.
func ApplyTriggers(triggers []config.Trigger, repoRoot, modRoot string, files []string, pkgs []golist.Package) []Fired {
	var fired []Fired
	for i, t := range triggers {
		matched := matchingFiles(t.Files, repoRoot, files)
		if len(matched) == 0 {
			continue
		}
		f := Fired{Index: i, Files: matched}
		if t.Test.All {
			for _, p := range pkgs {
				f.Packages = append(f.Packages, p.ImportPath)
			}
		}
		for _, pattern := range t.Test.Patterns {
			selected := matchPattern(pattern, modRoot, pkgs)
			if len(selected) == 0 {
				f.Unknown = append(f.Unknown, pattern)
			}
			f.Packages = append(f.Packages, selected...)
		}
		slices.Sort(f.Packages)
		f.Packages = slices.Compact(f.Packages)
		fired = append(fired, f)
	}
	return fired
}

// matchingFiles returns the changed files (as repo-relative, slash-separated
// paths) matched by one of the trigger entries: the exact file, or anything
// under a directory.
func matchingFiles(entries []string, repoRoot string, files []string) []string {
	var matched []string
	for _, file := range files {
		rel, err := filepath.Rel(repoRoot, file)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		for _, e := range entries {
			if rel == e || strings.HasPrefix(rel, e+"/") || e == "." {
				matched = append(matched, rel)
				break
			}
		}
	}
	return matched
}

// matchPattern returns the import paths of the packages matched by a
// pattern relative to modRoot: "./pkg/api" (that package) or "./e2e/..."
// (that directory's package, if any, and every package below it).
func matchPattern(pattern, modRoot string, pkgs []golist.Package) []string {
	dir, recursive := strings.CutSuffix(pattern, "/...")
	dir = filepath.Join(modRoot, filepath.FromSlash(dir))
	var out []string
	for _, p := range pkgs {
		if p.Dir == dir || recursive && strings.HasPrefix(p.Dir, dir+string(filepath.Separator)) {
			out = append(out, p.ImportPath)
		}
	}
	return out
}
