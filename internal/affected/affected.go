// Package affected computes which packages are affected by a set of changed
// files: it maps files to the packages that own them, then walks the reverse
// import graph.
//
// It is pure (no exec, no I/O): inputs come from internal/git and
// internal/golist.
package affected

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/quentinalbertone/goaffected/internal/golist"
)

// Owners maps files to the package that owns them.
type Owners struct {
	byDir    map[string]string // package dir -> import path
	embedded map[string]string // absolute embedded file -> import path
}

// NewOwners indexes pkgs. Package dirs must be absolute (as go list gives them).
func NewOwners(pkgs []golist.Package) *Owners {
	o := &Owners{byDir: map[string]string{}, embedded: map[string]string{}}
	for _, p := range pkgs {
		o.byDir[p.Dir] = p.ImportPath
		for _, e := range p.EmbedFiles {
			o.embedded[filepath.Join(p.Dir, filepath.FromSlash(e))] = p.ImportPath
		}
	}
	return o
}

// owner returns the import path of the package owning file (an absolute
// path). A file is owned by package P only if it is:
//
//  1. directly in P's directory;
//  2. anywhere under a testdata/ directory of P;
//  3. embedded by P (//go:embed).
//
// Anything else (vendor/, .github/, docs/, ...) has no owner.
func (o *Owners) owner(file string) (string, bool) {
	file = filepath.Clean(file)
	dir := filepath.Dir(file)
	if pkg, ok := o.byDir[dir]; ok {
		return pkg, true
	}
	if pkg, ok := o.embedded[file]; ok {
		return pkg, true
	}
	// Walk up looking for <package dir>/testdata. Keep going past a testdata
	// that doesn't belong to a package: testdata can be nested.
	for d := dir; ; d = filepath.Dir(d) {
		if filepath.Base(d) == "testdata" {
			if pkg, ok := o.byDir[filepath.Dir(d)]; ok {
				return pkg, true
			}
		}
		if filepath.Dir(d) == d {
			return "", false
		}
	}
}

// affectsImporters reports whether a change to file, owned by a package, can
// change what the package's importers compile:
//
//   - a non-test .go file directly in the package dir: yes, even if it was
//     deleted or is excluded by the current build tags (the rule uses the
//     name, not go list's GoFiles, which only has existing, selected files);
//   - a file embedded by a non-test //go:embed: yes, it is compiled in;
//   - anything else (*_test.go, testdata/, YAML or templates read at run
//     time): no, only the package's own tests can see it.
//
// v1 supports pure Go only: cgo and assembly sources (.c, .s, ...) count as
// "anything else".
func (o *Owners) affectsImporters(file string) bool {
	file = filepath.Clean(file)
	if _, ok := o.embedded[file]; ok {
		return true
	}
	if _, ok := o.byDir[filepath.Dir(file)]; !ok {
		return false // owned through testdata/ (go list never reports testdata packages)
	}
	return filepath.Ext(file) == ".go" && !strings.HasSuffix(file, "_test.go")
}

// Packages maps files to their owning packages, as sorted, de-duplicated
// import paths:
//   - code: packages whose compiled code changed; their importers are affected;
//   - testOnly: packages where only tests or test inputs changed; they are
//     affected alone. A package already in code is not repeated here.
//
// unowned lists the files that have no owner.
func (o *Owners) Packages(files []string) (code, testOnly, unowned []string) {
	for _, f := range files {
		pkg, ok := o.owner(f)
		switch {
		case !ok:
			unowned = append(unowned, f)
		case o.affectsImporters(f):
			code = append(code, pkg)
		default:
			testOnly = append(testOnly, pkg)
		}
	}
	slices.Sort(code)
	code = slices.Compact(code)
	testOnly = slices.DeleteFunc(testOnly, func(p string) bool {
		_, inCode := slices.BinarySearch(code, p)
		return inCode
	})
	slices.Sort(testOnly)
	return code, slices.Compact(testOnly), unowned
}

// ReverseGraph returns, for each package, the packages that import it,
// counting test imports (TestImports and XTestImports). Self-edges (an
// external test package importing its own package) are dropped.
func ReverseGraph(pkgs []golist.Package) map[string][]string {
	reverse := map[string][]string{}
	for _, p := range pkgs {
		deps := slices.Concat(p.Imports, p.TestImports, p.XTestImports)
		slices.Sort(deps)
		for _, dep := range slices.Compact(deps) {
			if dep != p.ImportPath {
				reverse[dep] = append(reverse[dep], p.ImportPath)
			}
		}
	}
	return reverse
}

// Walk returns the changed packages plus every package that imports one of
// them, directly or transitively, sorted.
func Walk(reverse map[string][]string, changed []string) []string {
	seen := map[string]bool{}
	queue := slices.Clone(changed)
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		if seen[p] {
			continue
		}
		seen[p] = true
		queue = append(queue, reverse[p]...)
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}
