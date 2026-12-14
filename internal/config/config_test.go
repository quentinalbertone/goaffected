package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	const file = `
# Dependencies changed: test everything.
triggers:
  - files: [go.mod, go.sum]
    test: all

  # The checkout e2e tests exercise pkg/order end to end, both ways.
  - files: [pkg/order/]
    test: [./e2e/checkout]
  - files: [./e2e/checkout]
    test: [./pkg/order]

  # Templates read from disk at runtime by pkg/invoice (not embedded).
  - files: [deploy/templates/]
    test: [./pkg/invoice, ./e2e/...]
`
	cfg, err := Parse(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{Triggers: []Trigger{
		{Files: []string{"go.mod", "go.sum"}, Test: Targets{All: true}},
		// Paths are normalized: trailing slash and leading ./ removed.
		{Files: []string{"pkg/order"}, Test: Targets{Patterns: []string{"./e2e/checkout"}}},
		{Files: []string{"e2e/checkout"}, Test: Targets{Patterns: []string{"./pkg/order"}}},
		{Files: []string{"deploy/templates"}, Test: Targets{Patterns: []string{"./pkg/invoice", "./e2e/..."}}},
	}}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("config:\n got  %+v\n want %+v", cfg, want)
	}
}

func TestParseTestImports(t *testing.T) {
	for _, mode := range []TestImports{TestImportsDirect, TestImportsTransitive} {
		cfg, err := Parse(strings.NewReader("test_imports: " + string(mode) + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.TestImports != mode {
			t.Errorf("test_imports = %q, want %q", cfg.TestImports, mode)
		}
	}
	cfg, err := Parse(strings.NewReader("triggers: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TestImports != "" {
		t.Errorf("unset test_imports = %q, want empty (the caller picks the default)", cfg.TestImports)
	}
}

func TestParseConditions(t *testing.T) {
	const file = `
conditions:
  # The e2e suite starts the binary: slow, run it on demand.
  e2e: [./e2e/...]
  # In e2e too: needs both -with e2e and -with load.
  load: [./e2e/load/, ./pkg/search/bench]
  terraform-acc: [./pkg/resources/..., ./pkg/datasources/...]
`
	cfg, err := Parse(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"e2e": {"./e2e/..."},
		// Patterns are normalized like a trigger's test list.
		"load":          {"./e2e/load", "./pkg/search/bench"},
		"terraform-acc": {"./pkg/resources/...", "./pkg/datasources/..."},
	}
	if !reflect.DeepEqual(cfg.Conditions, want) {
		t.Errorf("conditions:\n got  %v\n want %v", cfg.Conditions, want)
	}
}

func TestParseEmptyFile(t *testing.T) {
	cfg, err := Parse(strings.NewReader("# no triggers yet\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Triggers) != 0 {
		t.Errorf("triggers = %+v, want none", cfg.Triggers)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		wantErr string // substring of the error message
	}{
		{
			name:    "typo in a key is reported, not ignored",
			file:    "triggers:\n  - file: [go.mod]\n    test: all\n",
			wantErr: "field file not found",
		},
		{
			name:    "test is neither all nor a list",
			file:    "triggers:\n  - files: [go.mod]\n    test: everything\n",
			wantErr: `line 3: test must be "all"`,
		},
		{
			name:    "test_imports with an unknown value",
			file:    "test_imports: shallow\n",
			wantErr: `line 1: test_imports must be "transitive" or "direct"`,
		},
		{
			name:    "missing files",
			file:    "triggers:\n  - test: all\n",
			wantErr: "triggers[0]: files is empty",
		},
		{
			name:    "missing test",
			file:    "triggers:\n  - files: [go.mod]\n",
			wantErr: "triggers[0]: test is empty",
		},
		{
			name:    "file outside the repository",
			file:    "triggers:\n  - files: [../shared/schema.json]\n    test: all\n",
			wantErr: `files[0] "../shared/schema.json" must be a path inside the repository`,
		},
		{
			name:    "absolute file path",
			file:    "triggers:\n  - files: [/etc/hosts]\n    test: all\n",
			wantErr: `files[0] "/etc/hosts" must be a path inside the repository`,
		},
		{
			name:    "full import path instead of ./ pattern",
			file:    "triggers:\n  - files: [pkg/order]\n    test: [github.com/quentinalbertone/goaffected/e2e/checkout]\n",
			wantErr: `test[0] "github.com/quentinalbertone/goaffected/e2e/checkout" must be a package path relative to the module root`,
		},
		{
			name:    "pattern without ./",
			file:    "triggers:\n  - files: [pkg/order]\n    test: [e2e/checkout]\n",
			wantErr: `test[0] "e2e/checkout" must be a package path relative to the module root`,
		},
		{
			name:    "pattern escaping the module",
			file:    "triggers:\n  - files: [pkg/order]\n    test: [./../other/...]\n",
			wantErr: `test[0] "./../other/..." must be a package path relative to the module root`,
		},
		{
			name:    "condition keyword with a space",
			file:    "conditions:\n  e2e tests: [./e2e/...]\n",
			wantErr: `conditions: keyword "e2e tests" must be letters, digits, - or _`,
		},
		{
			name:    "condition keyword with a comma (-with splits on commas)",
			file:    "conditions:\n  \"e2e,load\": [./e2e/...]\n",
			wantErr: `conditions: keyword "e2e,load" must be letters, digits, - or _`,
		},
		{
			name:    "condition without patterns",
			file:    "conditions:\n  e2e: []\n",
			wantErr: "conditions.e2e is empty",
		},
		{
			name:    "condition pattern without ./",
			file:    "conditions:\n  e2e: [./e2e/checkout, e2e/load]\n",
			wantErr: `conditions.e2e[1] "e2e/load" must be a package path relative to the module root`,
		},
		{
			name:    "condition keyword defined twice",
			file:    "conditions:\n  e2e: [./e2e/checkout]\n  e2e: [./e2e/load]\n",
			wantErr: "already defined",
		},
		{
			name:    "condition given a single pattern instead of a list",
			file:    "conditions:\n  e2e: ./e2e/...\n",
			wantErr: "line 2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tt.file))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestCleanPattern(t *testing.T) {
	tests := []struct{ in, want string }{
		{".", "."},
		{"./...", "./..."},
		{"./pkg/order", "./pkg/order"},
		{"./pkg/order/", "./pkg/order"},
		{"./e2e/...", "./e2e/..."},
		{"./e2e/./checkout", "./e2e/checkout"},
	}
	for _, tt := range tests {
		if got, ok := cleanPattern(tt.in); !ok || got != tt.want {
			t.Errorf("cleanPattern(%q) = %q, %v; want %q", tt.in, got, ok, tt.want)
		}
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()

	_, err := Load(filepath.Join(dir, DefaultFile))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: err = %v, want fs.ErrNotExist (so the caller can treat the default file as optional)", err)
	}

	path := filepath.Join(dir, DefaultFile)
	if err := os.WriteFile(path, []byte("triggers:\n  - files: [go.mod]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Load(path)
	if err == nil || !strings.HasPrefix(err.Error(), path+": ") {
		t.Errorf("invalid file: err = %v, want it to start with the file path", err)
	}
}
