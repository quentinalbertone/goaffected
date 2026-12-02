package affected

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/quentinalbertone/goaffected/internal/golist"
)

// The fixtures describe goaffected itself, as `go list` would report it..
const repo = "/home/dev/go/src/github.com/quentinalbertone/goaffected"

const (
	mainPkg   = "github.com/quentinalbertone/goaffected" // main.go at the repo root
	affected  = "github.com/quentinalbertone/goaffected/internal/affected"
	configPkg = "github.com/quentinalbertone/goaffected/internal/config"
	git       = "github.com/quentinalbertone/goaffected/internal/git"
	golistP   = "github.com/quentinalbertone/goaffected/internal/golist"
	testrepo  = "github.com/quentinalbertone/goaffected/internal/testrepo"
)

var goaffectedPackages = []golist.Package{
	{
		ImportPath:  mainPkg,
		Dir:         repo,
		Imports:     []string{"context", "flag", "fmt", affected, configPkg, git, golistP},
		TestImports: []string{"bytes", "testing", testrepo},
	},
	{
		ImportPath:  affected,
		Dir:         repo + "/internal/affected",
		Imports:     []string{"path/filepath", "slices", golistP},
		TestImports: []string{"testing"},
	},
	{
		ImportPath:  configPkg,
		Dir:         repo + "/internal/config",
		Imports:     []string{"embed", "go.yaml.in/yaml/v3"},
		EmbedFiles:  []string{"defaults/goaffected.yaml"}, // //go:embed defaults/goaffected.yaml
		TestImports: []string{"testing"},
	},
	{
		ImportPath:  git,
		Dir:         repo + "/internal/git",
		Imports:     []string{"context", "os/exec"},
		TestImports: []string{"testing", testrepo},
	},
	{
		ImportPath:   golistP,
		Dir:          repo + "/internal/golist",
		Imports:      []string{"context", "encoding/json", "os/exec"},
		TestImports:  []string{"testing"},
		XTestImports: []string{"fmt", golistP}, // example_test.go, package golist_test
	},
	{
		ImportPath: testrepo,
		Dir:        repo + "/internal/testrepo",
		Imports:    []string{"os/exec", "testing"},
	},
}

func TestOwner(t *testing.T) {
	tests := []struct {
		name string
		file string // relative to the repo root
		want string // owning package, "" = no owner
	}{
		// A file belongs to the package of its directory, whatever its type.
		{"Go file", "internal/git/git.go", git},
		{"test file", "internal/git/git_test.go", git},
		{"non-Go file next to the code", "internal/affected/README.md", affected},
		{"main.go at the root", "main.go", mainPkg},
		{"any file at the root, since the root is a package", "PLAN.md", mainPkg},

		// Test fixtures belong to the package whose tests read them, however deep.
		{"testdata fixture", "internal/config/testdata/triggers.yaml", configPkg},
		{"nested testdata fixture", "internal/golist/testdata/modules/vendored/go.mod", golistP},

		// Embedded files belong to the package that embeds them.
		{"embedded default config", "internal/config/defaults/goaffected.yaml", configPkg},
		{"same folder, but not embedded", "internal/config/defaults/example.yaml", ""},

		// Everything else is ignored, even though the repo root is a package.
		{"the internal folder itself is not a package", "internal/README.md", ""},
		{"docs", "docs/usage.md", ""},
		{"CI config", ".github/workflows/test.yml", ""},
		{"vendored dependency", "vendor/go.yaml.in/yaml/v3/yaml.go", ""},
		{"e2e test excluded by build tags (not loaded without -tags e2e)", "e2e/cli_test.go", ""},
	}
	owners := NewOwners(goaffectedPackages)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := owners.owner(filepath.Join(repo, tt.file))
			if got != tt.want {
				t.Errorf("owner of %s = %q, want %q", tt.file, got, tt.want)
			}
		})
	}
}

// Packages splits owned files in two: a change to the package's compiled code
// affects its importers (code), a change only its own tests can see doesn't
// (testOnly).
func TestPackages(t *testing.T) {
	tests := []struct {
		name     string
		changed  []string // relative to the repo root
		code     []string
		testOnly []string
		unowned  []string // relative to the repo root
	}{
		{
			name:    "Go file: compiled into the package, importers affected",
			changed: []string{"internal/golist/golist.go"},
			code:    []string{golistP},
		},
		{
			name:    "Go file excluded by build tags, or deleted: still code",
			changed: []string{"internal/git/git_windows.go"},
			code:    []string{git},
		},
		{
			name:    "embedded file: compiled into the package, importers affected",
			changed: []string{"internal/config/defaults/goaffected.yaml"},
			code:    []string{configPkg},
		},
		{
			name:     "test file: never compiled into importers",
			changed:  []string{"internal/golist/golist_test.go"},
			testOnly: []string{golistP},
		},
		{
			name:     "testdata fixture: read by the package's own tests",
			changed:  []string{"internal/config/testdata/triggers.yaml"},
			testOnly: []string{configPkg},
		},
		{
			name:     "Go file under testdata: a fixture, not code",
			changed:  []string{"internal/golist/testdata/modules/vendored/main.go"},
			testOnly: []string{golistP},
		},
		{
			name:     "non-Go file next to the code, not embedded",
			changed:  []string{"internal/affected/README.md"},
			testOnly: []string{affected},
		},
		{
			name:     "go.mod at the root: the root package alone (dependency bumps need a trigger)",
			changed:  []string{"go.mod"},
			testOnly: []string{mainPkg},
		},
		{
			name:    "code and test changed in the same package: listed once, as code",
			changed: []string{"internal/golist/golist.go", "internal/golist/golist_test.go"},
			code:    []string{golistP},
		},
		{
			name:     "a mix",
			changed:  []string{"internal/git/git.go", "internal/config/config_test.go", "docs/usage.md", "vendor/go.yaml.in/yaml/v3/yaml.go"},
			code:     []string{git},
			testOnly: []string{configPkg},
			unowned:  []string{"docs/usage.md", "vendor/go.yaml.in/yaml/v3/yaml.go"},
		},
	}
	owners := NewOwners(goaffectedPackages)
	abs := func(files []string) []string {
		var out []string
		for _, f := range files {
			out = append(out, repo+"/"+f)
		}
		return out
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, testOnly, unowned := owners.Packages(abs(tt.changed))
			if !slices.Equal(code, tt.code) {
				t.Errorf("code = %v, want %v", code, tt.code)
			}
			if !slices.Equal(testOnly, tt.testOnly) {
				t.Errorf("testOnly = %v, want %v", testOnly, tt.testOnly)
			}
			if want := abs(tt.unowned); !slices.Equal(unowned, want) {
				t.Errorf("unowned = %v, want %v", unowned, want)
			}
		})
	}
}

func TestReverseGraph(t *testing.T) {
	reverse := ReverseGraph(goaffectedPackages)

	importers := func(pkg string) []string { return slices.Sorted(slices.Values(reverse[pkg])) }

	if got, want := importers(golistP), []string{mainPkg, affected}; !slices.Equal(got, want) {
		t.Errorf("importers of golist = %v, want %v", got, want)
	}
	// testrepo is only imported by tests: those edges count too.
	if got, want := importers(testrepo), []string{mainPkg, git}; !slices.Equal(got, want) {
		t.Errorf("importers of testrepo = %v, want %v", got, want)
	}
	// golist's own example_test.go (package golist_test) must not make golist
	// an importer of itself.
	if slices.Contains(reverse[golistP], golistP) {
		t.Errorf("golist must not import itself: %v", reverse[golistP])
	}
	// Nothing imports a main package.
	if got := reverse[mainPkg]; len(got) != 0 {
		t.Errorf("importers of the main package = %v, want none", got)
	}
}

func TestWalk(t *testing.T) {
	reverse := ReverseGraph(goaffectedPackages)
	tests := []struct {
		name    string
		changed []string
		want    []string
	}{
		{
			name:    "golist: affected and main import it",
			changed: []string{golistP},
			want:    []string{mainPkg, affected, golistP},
		},
		{
			name:    "testrepo: only imported by tests, still re-tested",
			changed: []string{testrepo},
			want:    []string{mainPkg, git, testrepo},
		},
		{
			name:    "git: only main imports it",
			changed: []string{git},
			want:    []string{mainPkg, git},
		},
		{
			name:    "main package: nothing imports it",
			changed: []string{mainPkg},
			want:    []string{mainPkg},
		},
		{
			name:    "several packages: union of their importers",
			changed: []string{git, configPkg},
			want:    []string{mainPkg, configPkg, git},
		},
		{
			name:    "nothing changed",
			changed: nil,
			want:    []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Walk(reverse, tt.changed); !slices.Equal(got, tt.want) {
				t.Errorf("Walk(%v)\n got  %v\n want %v", tt.changed, got, tt.want)
			}
		})
	}
}

func TestWalkTestImportCycle(t *testing.T) {
	// Real imports can't form a cycle, test imports can. If testrepo
	// imported git (e.g. to reuse RepoRoot), git's tests importing testrepo
	// would close the loop: the walk must still terminate.
	reverse := ReverseGraph([]golist.Package{
		{ImportPath: git, TestImports: []string{testrepo}},
		{ImportPath: testrepo, Imports: []string{git}},
	})
	if got, want := Walk(reverse, []string{git}), []string{git, testrepo}; !slices.Equal(got, want) {
		t.Errorf("Walk = %v, want %v", got, want)
	}
}
