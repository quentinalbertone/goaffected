package main

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/quentinalbertone/goaffected/internal/config"
	"github.com/quentinalbertone/goaffected/internal/testrepo"
)

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		want    options
		wantErr error
	}{
		{
			name: "base only",
			args: []string{"-base", "main"},
			want: options{dir: ".", base: "main"},
		},
		{
			name: "all flags",
			args: []string{"-C", "../repo", "-base", "abc123", "-tags", "e2e,integration", "-config", "x.yaml", "-v"},
			want: options{dir: "../repo", base: "abc123", tags: []string{"e2e", "integration"}, config: "x.yaml", verbose: true},
		},
		{
			name: "space separated tags",
			args: []string{"-base", "main", "-tags", "e2e integration"},
			want: options{dir: ".", base: "main", tags: []string{"e2e", "integration"}},
		},
		{
			name: "test imports",
			args: []string{"-test-imports", "direct"},
			want: options{dir: ".", base: "main", testImports: config.TestImportsDirect},
		},
		{name: "unknown test imports mode", args: []string{"-test-imports", "shallow"}, wantErr: errUsage},
		{
			name: "with: comma-separated",
			args: []string{"-with", "e2e,sandbox"},
			want: options{dir: ".", base: "main", with: keywords{"e2e", "sandbox"}},
		},
		{
			name: "with: repeated",
			args: []string{"-with", "e2e", "-with", "sandbox"},
			want: options{dir: ".", base: "main", with: keywords{"e2e", "sandbox"}},
		},
		{
			name: "with: both forms",
			args: []string{"-with", "e2e,sandbox", "-with", "terraform-acc"},
			want: options{dir: ".", base: "main", with: keywords{"e2e", "sandbox", "terraform-acc"}},
		},
		{
			// CI: -with "$KEYWORDS" with nothing to enable.
			name: "with: empty value enables nothing",
			args: []string{"-with", ""},
			want: options{dir: ".", base: "main"},
		},
		{name: "defaults", args: nil, want: options{dir: ".", base: "main"}},
		{name: "empty dir", args: []string{"-C", ""}, wantErr: errUsage},
		{name: "empty base", args: []string{"-base", ""}, wantErr: errUsage},
		{name: "unknown flag", args: []string{"-base", "main", "-nope"}, wantErr: errUsage},
		{name: "extra argument", args: []string{"-base", "main", "./..."}, wantErr: errUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			got, err := parseFlags(tt.args, &stderr)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if got.dir != tt.want.dir || got.base != tt.want.base || got.config != tt.want.config ||
				got.verbose != tt.want.verbose || !slices.Equal(got.tags, tt.want.tags) || got.testImports != tt.want.testImports ||
				!slices.Equal(got.with, tt.want.with) {
				t.Errorf("options = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// testModule is the module path used by the end-to-end fixtures: a small
// copy of goaffected's own layout.
const testModule = "github.com/quentinalbertone/goaffected"

// newGoaffectedRepo creates a git repo shaped like goaffected, plus extra
// files, commits it on main and switches to a feature branch:
//
//	main.go                 imports internal/affected, internal/git, internal/golist
//	internal/affected/      imports internal/golist
//	internal/golist/        testdata/list.json
//	internal/git/
//	docs/usage.md
func newGoaffectedRepo(t *testing.T, extra map[string]string) string {
	t.Helper()
	t.Setenv("GOWORK", "off")
	files := map[string]string{
		"go.mod": "module " + testModule + "\n\ngo 1.22\n",
		"main.go": `package main

import (
	_ "` + testModule + `/internal/affected"
	_ "` + testModule + `/internal/git"
	_ "` + testModule + `/internal/golist"
)

func main() {}
`,
		"internal/affected/affected.go":      "package affected\n\nimport _ \"" + testModule + "/internal/golist\"\n",
		"internal/golist/golist.go":          "package golist\n",
		"internal/golist/testdata/list.json": "{\"ImportPath\": \"example.com/a\"}\n",
		"internal/git/git.go":                "package git\n",
		"docs/usage.md":                      "# goaffected: usage examples\n",
	}
	maps.Copy(files, extra)
	root := testrepo.New(t, files)
	testrepo.Git(t, root, "switch", "-q", "-c", "feature")
	return root
}

// output builds the expected stdout: one import path per line.
func output(pkgs ...string) string {
	var b strings.Builder
	for _, p := range pkgs {
		b.WriteString(p)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestRun(t *testing.T) {
	root := newGoaffectedRepo(t, nil)

	tests := []struct {
		name    string
		changes map[string]string // files edited on the feature branch (not committed)
		want    string
	}{
		{
			name: "nothing changed: no output",
			want: "",
		},
		{
			name:    "golist changed: affected and main import it",
			changes: map[string]string{"internal/golist/golist.go": "package golist // changed\n"},
			want:    output(testModule, testModule+"/internal/affected", testModule+"/internal/golist"),
		},
		{
			name:    "golist test fixture changed: golist alone, its importers don't see testdata",
			changes: map[string]string{"internal/golist/testdata/list.json": "{\"ImportPath\": \"example.com/b\"}\n"},
			want:    output(testModule + "/internal/golist"),
		},
		{
			name:    "golist test added: golist alone, tests aren't compiled into importers",
			changes: map[string]string{"internal/golist/golist_test.go": "package golist\n"},
			want:    output(testModule + "/internal/golist"),
		},
		{
			name:    "git changed: only main imports it",
			changes: map[string]string{"internal/git/git.go": "package git // changed\n"},
			want:    output(testModule, testModule+"/internal/git"),
		},
		{
			name:    "main.go changed: nothing imports a main package",
			changes: map[string]string{"main.go": "package main\n\nfunc main() {}\n"},
			want:    output(testModule),
		},
		{
			name:    "docs changed: nothing to test",
			changes: map[string]string{"docs/usage.md": "# goaffected: usage examples (updated)\n"},
			want:    "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testrepo.Git(t, root, "reset", "-q", "--hard")
			testrepo.Git(t, root, "clean", "-q", "-fd") // drop files added by the previous case
			testrepo.Write(t, root, tt.changes)

			var stdout, stderr bytes.Buffer
			if err := run([]string{"-C", root, "-v"}, &stdout, &stderr); err != nil {
				t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
			}
			if got := stdout.String(); got != tt.want {
				t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", got, tt.want, stderr.String())
			}
		})
	}
}

// Triggers from .goaffected.yaml add packages the import graph can't see.
func TestRunTriggers(t *testing.T) {
	root := newGoaffectedRepo(t, map[string]string{
		// e2e suite that doesn't import the code it tests (it runs the binary).
		"e2e/cli/cli_test.go": "package cli\n",
		".goaffected.yaml": `triggers:
  - files: [go.mod, go.sum]
    test: all
  - files: [internal/git/]           # git changed: run the CLI e2e suite
    test: [./e2e/cli]
  - files: [e2e/cli/]                # e2e changed: re-test git, not its importers
    test: [./internal/git]
  - files: [docs/usage.md]
    test: [./e2e/missing]            # typo
`,
	})

	tests := []struct {
		name     string
		changes  map[string]string
		want     string
		wantWarn string // substring expected on stderr, "" = no warning
	}{
		{
			name:    "git changed: graph (main) + trigger (e2e/cli)",
			changes: map[string]string{"internal/git/git.go": "package git // changed\n"},
			want:    output(testModule, testModule+"/e2e/cli", testModule+"/internal/git"),
		},
		{
			name:    "e2e changed: trigger adds git but not main (one hop)",
			changes: map[string]string{"e2e/cli/cli_test.go": "package cli // new case\n"},
			want:    output(testModule+"/e2e/cli", testModule+"/internal/git"),
		},
		{
			name:    "go.mod changed: everything",
			changes: map[string]string{"go.mod": "module " + testModule + "\n\ngo 1.23\n"},
			want: output(testModule, testModule+"/e2e/cli", testModule+"/internal/affected",
				testModule+"/internal/git", testModule+"/internal/golist"),
		},
		{
			name:     "pattern matching no package: warning, nothing added",
			changes:  map[string]string{"docs/usage.md": "# updated\n"},
			want:     "",
			wantWarn: `trigger pattern matches no package`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testrepo.Git(t, root, "reset", "-q", "--hard")
			testrepo.Git(t, root, "clean", "-q", "-fd") // drop files added by the previous case
			testrepo.Write(t, root, tt.changes)

			var stdout, stderr bytes.Buffer
			if err := run([]string{"-C", root}, &stdout, &stderr); err != nil {
				t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
			}
			if got := stdout.String(); got != tt.want {
				t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", got, tt.want, stderr.String())
			}
			if tt.wantWarn == "" && stderr.Len() != 0 {
				t.Errorf("unexpected stderr:\n%s", stderr.String())
			}
			if tt.wantWarn != "" && !strings.Contains(stderr.String(), tt.wantWarn) {
				t.Errorf("stderr should contain %q, got:\n%s", tt.wantWarn, stderr.String())
			}
		})
	}
}

// Conditions in .goaffected.yaml gate packages behind keywords: they are
// printed only with -with. The CLI e2e suite is slow, and internal/golist's
// tests parse a large go list fixture.
func TestRunConditions(t *testing.T) {
	root := newGoaffectedRepo(t, map[string]string{
		"e2e/cli/cli_test.go": "package cli\n",
		".goaffected.yaml": `triggers:
  - files: [internal/git/]           # git changed: run the CLI e2e suite
    test: [./e2e/cli]
conditions:
  e2e: [./e2e/...]
  slow: [./internal/golist]
  load: [./e2e/load]                 # typo: no such package
`,
	})

	var (
		gitChanged    = map[string]string{"internal/git/git.go": "package git // changed\n"}
		golistChanged = map[string]string{"internal/golist/golist.go": "package golist // changed\n"}
	)
	tests := []struct {
		name     string
		changes  map[string]string
		args     []string
		want     string
		wantLogs []string // substrings expected on stderr, none = stderr empty
	}{
		{
			name:    "git changed, no -with: the e2e suite selected by the trigger is left out",
			changes: gitChanged,
			want:    output(testModule, testModule+"/internal/git"),
		},
		{
			name:    "git changed, -with e2e: the e2e suite runs",
			changes: gitChanged,
			args:    []string{"-with", "e2e"},
			want:    output(testModule, testModule+"/e2e/cli", testModule+"/internal/git"),
		},
		{
			name:     "-v says what was left out, and which keywords would print it",
			changes:  gitChanged,
			args:     []string{"-v"},
			want:     output(testModule, testModule+"/internal/git"),
			wantLogs: []string{"gated package left out", "package=" + testModule + "/e2e/cli", "missing=[e2e]"},
		},
		{
			name:    "gated package changed: left out, its importers are still tested",
			changes: golistChanged,
			want:    output(testModule, testModule+"/internal/affected"),
		},
		{
			name:    "gated package changed, -with slow: tested too",
			changes: golistChanged,
			args:    []string{"-with", "slow"},
			want:    output(testModule, testModule+"/internal/affected", testModule+"/internal/golist"),
		},
		{
			name:     "enabled keyword with a pattern matching no package: warning",
			changes:  gitChanged,
			args:     []string{"-with", "e2e,load"},
			want:     output(testModule, testModule+"/e2e/cli", testModule+"/internal/git"),
			wantLogs: []string{"condition pattern matches no package", "condition=load", "pattern=./e2e/load"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testrepo.Git(t, root, "reset", "-q", "--hard")
			testrepo.Git(t, root, "clean", "-q", "-fd")
			testrepo.Write(t, root, tt.changes)

			var stdout, stderr bytes.Buffer
			if err := run(append([]string{"-C", root}, tt.args...), &stdout, &stderr); err != nil {
				t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
			}
			if got := stdout.String(); got != tt.want {
				t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", got, tt.want, stderr.String())
			}
			if len(tt.wantLogs) == 0 && stderr.Len() != 0 {
				t.Errorf("unexpected stderr:\n%s", stderr.String())
			}
			for _, want := range tt.wantLogs {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr should contain %q, got:\n%s", want, stderr.String())
				}
			}
		})
	}
}

// -with without conditions in the config, or with a keyword the config
// doesn't define, is a usage error: a typo would otherwise silently leave
// packages out.
func TestRunUnknownKeyword(t *testing.T) {
	root := newGoaffectedRepo(t, nil)
	configs := t.TempDir()
	testrepo.Write(t, configs, map[string]string{
		"conditions.yaml": "conditions:\n  e2e: [./e2e/...]\n  slow: [./internal/golist]\n",
		"triggers.yaml":   "triggers:\n  - files: [go.mod]\n    test: all\n",
	})

	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{
			name:       "typo: the defined keywords are listed",
			args:       []string{"-config", filepath.Join(configs, "conditions.yaml"), "-with", "e2e,slwo"},
			wantStderr: `-with: unknown keyword "slwo" (` + filepath.Join(configs, "conditions.yaml") + " defines: e2e, slow)",
		},
		{
			name:       "config without conditions: about -with, not a keyword",
			args:       []string{"-config", filepath.Join(configs, "triggers.yaml"), "-with", "e2e,slow"},
			wantStderr: "-with: needs conditions, but " + filepath.Join(configs, "triggers.yaml") + " has none\n",
		},
		{
			name:       "no config file: about -with, not a keyword",
			args:       []string{"-with", "e2e,slow"},
			wantStderr: "-with: needs conditions, but there is no config file (.goaffected.yaml at the repository root, or -config)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(append([]string{"-C", root}, tt.args...), &stdout, &stderr)
			if !errors.Is(err, errUsage) {
				t.Errorf("err = %v, want a usage error (exit 2)", err)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr should contain %q, got:\n%s", tt.wantStderr, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
		})
	}
}

// -config is used as given (relative to the current directory, like any
// other CLI path), not relative to -C: configs often live outside the
// analysed repository, like local-test/<repo>/.goaffected.yaml here.
func TestRunConfigFlag(t *testing.T) {
	root := newGoaffectedRepo(t, nil)
	testrepo.Write(t, root, map[string]string{"docs/usage.md": "# updated\n"})
	configs := t.TempDir() // e.g. ~/src/goaffected-configs, outside the repo
	testrepo.Write(t, configs, map[string]string{
		"shop/.goaffected.yaml": "triggers:\n  - files: [docs/]\n    test: [./internal/golist]\n",
		"shop/broken.yaml":      "triggers:\n  - file: [docs/]\n    test: all\n",
	})
	golistOnly := output(testModule + "/internal/golist")

	t.Run("absolute path outside the repository", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cfg := filepath.Join(configs, "shop/.goaffected.yaml")
		if err := run([]string{"-C", root, "-config", cfg}, &stdout, &stderr); err != nil {
			t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
		}
		if got := stdout.String(); got != golistOnly {
			t.Errorf("stdout = %q, want %q", got, golistOnly)
		}
	})
	t.Run("relative to the current directory, not to -C", func(t *testing.T) {
		t.Chdir(configs)
		var stdout, stderr bytes.Buffer
		if err := run([]string{"-C", root, "-config", "./shop/.goaffected.yaml"}, &stdout, &stderr); err != nil {
			t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
		}
		if got := stdout.String(); got != golistOnly {
			t.Errorf("stdout = %q, want %q", got, golistOnly)
		}
	})
	t.Run("missing file is an error when given explicitly", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cfg := filepath.Join(configs, "shop/nope.yaml")
		err := run([]string{"-C", root, "-config", cfg}, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), cfg) {
			t.Errorf("err = %v, want an error naming %s", err, cfg)
		}
	})
	t.Run("invalid file fails before anything is printed", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		err := run([]string{"-C", root, "-config", filepath.Join(configs, "shop/broken.yaml")}, &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), "field file not found") {
			t.Errorf("err = %v, want the YAML error", err)
		}
		if stdout.Len() != 0 {
			t.Errorf("stdout = %q, want empty", stdout.String())
		}
	})
}

// An HTTP service: each handler's tests start the real server through
// testserver, which imports pkg/server, which registers every handler.
// With test_imports: transitive, any handler change re-tests all handlers.
func TestRunTestImports(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := testrepo.New(t, map[string]string{
		"go.mod":                         "module " + testModule + "\n\ngo 1.22\n",
		"main.go":                        "package main\n\nimport _ \"" + testModule + "/pkg/server\"\n\nfunc main() {}\n",
		"pkg/server/server.go":           "package server\n\nimport (\n\t_ \"" + testModule + "/handlers/orders\"\n\t_ \"" + testModule + "/handlers/users\"\n)\n",
		"pkg/testserver/testserver.go":   "package testserver\n\nimport _ \"" + testModule + "/pkg/server\"\n",
		"handlers/orders/orders.go":      "package orders\n",
		"handlers/orders/orders_test.go": "package orders_test\n\nimport _ \"" + testModule + "/pkg/testserver\"\n",
		"handlers/users/users.go":        "package users\n",
		"handlers/users/users_test.go":   "package users_test\n\nimport _ \"" + testModule + "/pkg/testserver\"\n",
		"ci/direct.yaml":                 "test_imports: direct\n",
	})
	testrepo.Git(t, root, "switch", "-q", "-c", "feature")
	testrepo.Write(t, root, map[string]string{"handlers/orders/orders.go": "package orders // new endpoint\n"})

	directConfig := filepath.Join(root, "ci/direct.yaml")
	var (
		all = output(testModule, testModule+"/handlers/orders", testModule+"/handlers/users",
			testModule+"/pkg/server", testModule+"/pkg/testserver")
		withoutOtherHandlers = output(testModule, testModule+"/handlers/orders",
			testModule+"/pkg/server", testModule+"/pkg/testserver")
	)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"default: transitive, users re-tested through testserver", nil, all},
		{"config test_imports: direct", []string{"-config", directConfig}, withoutOtherHandlers},
		{"flag", []string{"-test-imports", "direct"}, withoutOtherHandlers},
		{"flag overrides the config", []string{"-config", directConfig, "-test-imports", "transitive"}, all},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := run(append([]string{"-C", root}, tt.args...), &stdout, &stderr); err != nil {
				t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
			}
			if got := stdout.String(); got != tt.want {
				t.Errorf("stdout:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

// e2e tests behind a build tag are invisible to go list without -tags: the
// user gets a warning, and the right answer once the tag is passed.
func TestRunE2EBehindBuildTag(t *testing.T) {
	root := newGoaffectedRepo(t, map[string]string{
		"e2e/cli_test.go": "//go:build e2e\n\npackage e2e\n",
	})
	testrepo.Write(t, root, map[string]string{
		"e2e/cli_test.go": "//go:build e2e\n\npackage e2e // new scenario\n",
	})

	var stdout, stderr bytes.Buffer
	if err := run([]string{"-C", root}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 {
		t.Errorf("without -tags: stdout = %q, want empty", stdout.String())
	}
	if !strings.Contains(stderr.String(), "not in any loaded package") {
		t.Errorf("without -tags: expected a warning (shown even without -v), got:\n%s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"-C", root, "-tags", "e2e"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if got, want := stdout.String(), output(testModule+"/e2e"); got != want {
		t.Errorf("with -tags e2e: stdout = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Errorf("with -tags e2e: unexpected stderr:\n%s", stderr.String())
	}
}

// A CLI whose e2e tests live in their own module (tests/e2e/go.mod), with
// testscript scenarios, plus a vendor/ directory.
func TestRunNestedModuleAndVendor(t *testing.T) {
	root := newGoaffectedRepo(t, map[string]string{
		"tests/e2e/go.mod":                  "module " + testModule + "/tests/e2e\n\ngo 1.22\n",
		"tests/e2e/cli_test.go":             "package e2e\n",
		"tests/e2e/scenarios/version.txtar": "exec goaffected -h\n",
		"vendor/modules.txt":                "",
		"vendor/go.yaml.in/yaml/v3/go.mod":  "module go.yaml.in/yaml/v3\n",
		"vendor/go.yaml.in/yaml/v3/yaml.go": "package yaml\n",
	})
	testrepo.Write(t, root, map[string]string{
		"tests/e2e/cli_test.go":             "package e2e // changed\n",
		"tests/e2e/scenarios/version.txtar": "exec goaffected -v\n",
		"vendor/go.yaml.in/yaml/v3/yaml.go": "package yaml // bumped\n",
	})

	var stdout, stderr bytes.Buffer
	if err := run([]string{"-C", root, "-v"}, &stdout, &stderr); err != nil {
		t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty (nested module not analysed, vendor/ ignored)", stdout.String())
	}
	logs := stderr.String()
	if n := strings.Count(logs, "nested Go module"); n != 1 {
		t.Errorf("want one warning for tests/e2e, got %d:\n%s", n, logs)
	}
	if !strings.Contains(logs, "files=2") {
		t.Errorf("want the warning to count the 2 changed files of tests/e2e, got:\n%s", logs)
	}
	if strings.Contains(logs, "not in any loaded package") {
		t.Errorf("vendor/ and nested-module files must not trigger the Go-file warning:\n%s", logs)
	}
}

// The README's answer to the nested-module warning: run goaffected on the
// nested module itself. The parent module's changes are then out of scope,
// not Go files that went missing.
func TestRunInsideNestedModule(t *testing.T) {
	root := newGoaffectedRepo(t, map[string]string{
		"tests/e2e/go.mod":      "module " + testModule + "/tests/e2e\n\ngo 1.22\n",
		"tests/e2e/cli_test.go": "package e2e\n",
	})
	testrepo.Write(t, root, map[string]string{
		"internal/git/git.go":   "package git // changed\n",
		"tests/e2e/cli_test.go": "package e2e // changed\n",
	})

	var stdout, stderr bytes.Buffer
	if err := run([]string{"-C", filepath.Join(root, "tests/e2e"), "-v"}, &stdout, &stderr); err != nil {
		t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
	}
	if got, want := stdout.String(), output(testModule+"/tests/e2e"); got != want {
		t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", got, want, stderr.String())
	}
	logs := stderr.String()
	if strings.Contains(logs, "level=WARN") {
		t.Errorf("the parent module's changes must not warn:\n%s", logs)
	}
	if !strings.Contains(logs, "changes outside the analysed module are ignored") {
		t.Errorf("-v should say the parent module's changes were ignored:\n%s", logs)
	}
}

// A repository reached through a symlink (a symlinked home or workspace,
// /tmp on macOS): git resolves the link, go list doesn't. Both must agree,
// or no changed file finds its package and nothing is tested.
func TestRunThroughSymlink(t *testing.T) {
	root := newGoaffectedRepo(t, nil)
	testrepo.Write(t, root, map[string]string{"internal/git/git.go": "package git // changed\n"})
	link := filepath.Join(t.TempDir(), "goaffected")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	want := output(testModule, testModule+"/internal/git")

	t.Run("-C through the symlink", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if err := run([]string{"-C", link}, &stdout, &stderr); err != nil {
			t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
		}
		if got := stdout.String(); got != want {
			t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", got, want, stderr.String())
		}
		if stderr.Len() != 0 {
			t.Errorf("unexpected stderr:\n%s", stderr.String())
		}
	})
	t.Run("started from a subdirectory of the symlink", func(t *testing.T) {
		t.Chdir(filepath.Join(link, "internal"))
		var stdout, stderr bytes.Buffer
		if err := run(nil, &stdout, &stderr); err != nil {
			t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
		}
		if got := stdout.String(); got != want {
			t.Errorf("stdout:\n%s\nwant:\n%s\nstderr:\n%s", got, want, stderr.String())
		}
	})
}

func TestRunNotARepo(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-C", t.TempDir()}, &stdout, &stderr); err == nil {
		t.Error("expected an error outside a git repository")
	}
}

func TestPrintPackages(t *testing.T) {
	var out bytes.Buffer
	if err := printPackages(&out, []string{"b", "a", "b", "c"}); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "a\nb\nc\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}
