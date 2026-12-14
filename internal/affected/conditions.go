package affected

import (
	"slices"

	"github.com/quentinalbertone/goaffected/internal/golist"
)

// Gated is the result of Gate: the affected packages to print, and those
// left out because a keyword they need is not enabled.
type Gated struct {
	Kept    []string  // import paths, sorted and de-duplicated
	Dropped []Dropped // sorted by package
	// Unknown maps an enabled keyword to its patterns that match no loaded
	// package: a typo, or a package excluded by build tags. A disabled
	// keyword's patterns are not reported: they can't change the output, and
	// e2e packages behind a build tag would warn on every run without -tags.
	Unknown map[string][]string
}

// Dropped is an affected package that Gate left out.
type Dropped struct {
	Package string   // import path
	Missing []string // keywords it needs that are not enabled, sorted
}

// Gate filters the affected packages (import paths) through the config's
// conditions (keyword -> package patterns relative to modRoot). A package
// matched by the patterns of one or more keywords is kept only if all of
// them are enabled; a package matched by none is always kept.
//
// Gate only filters: it runs last, after the import graph and the triggers,
// so a gated package's importers are affected as usual.
func Gate(conds map[string][]string, enabled []string, modRoot string, pkgs []golist.Package, affected []string) Gated {
	var g Gated
	gates := map[string][]string{} // import path -> keywords whose patterns match it
	for kw, patterns := range conds {
		for _, pattern := range patterns {
			matched := matchPattern(pattern, modRoot, pkgs)
			if len(matched) == 0 && slices.Contains(enabled, kw) {
				if g.Unknown == nil {
					g.Unknown = map[string][]string{}
				}
				g.Unknown[kw] = append(g.Unknown[kw], pattern)
			}
			for _, p := range matched {
				gates[p] = append(gates[p], kw)
			}
		}
	}

	affected = slices.Clone(affected)
	slices.Sort(affected)
	for _, p := range slices.Compact(affected) {
		var missing []string
		for _, kw := range gates[p] {
			if !slices.Contains(enabled, kw) {
				missing = append(missing, kw)
			}
		}
		if len(missing) == 0 {
			g.Kept = append(g.Kept, p)
			continue
		}
		// Two patterns of one keyword can match the same package.
		slices.Sort(missing)
		g.Dropped = append(g.Dropped, Dropped{Package: p, Missing: slices.Compact(missing)})
	}
	return g
}
