// Package config loads the goaffected configuration file (.goaffected.yaml).
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"
)

// DefaultFile is the config file looked up at the repository root when
// -config is not given.
const DefaultFile = ".goaffected.yaml"

type Config struct {
	// TestImports is empty when the file doesn't set it: the caller picks
	// the default (TestImportsTransitive) or the -test-imports flag.
	TestImports TestImports `yaml:"test_imports"`
	Triggers    []Trigger   `yaml:"triggers"`
	// Conditions gate packages behind keywords: a package matched by a
	// keyword's patterns is printed only if that keyword is enabled (-with).
	// Keys are keywords, values are package patterns relative to the module
	// root, like a trigger's test list ("./e2e/...").
	Conditions map[string][]string `yaml:"conditions"`
}

// TestImports says how far a change travels through test imports (a
// package imported by another package's _test.go files only).
type TestImports string

const (
	// TestImportsTransitive follows test imports like code imports: a
	// package is re-tested whenever anything compiled into its test binary
	// changed, which is what go test's cache would re-run. The default.
	TestImportsTransitive TestImports = "transitive"

	// TestImportsDirect follows a test import only from a package whose own
	// files changed, and only one hop. Example: handlers' tests import
	// testserver, which imports the whole server. A change in testserver
	// re-tests the handlers; a change in one handler re-tests server and
	// testserver, but not every other handler.
	TestImportsDirect TestImports = "direct"
)

// ParseTestImports validates a test_imports value (config or flag).
func ParseTestImports(s string) (TestImports, error) {
	switch m := TestImports(s); m {
	case TestImportsTransitive, TestImportsDirect:
		return m, nil
	}
	return "", fmt.Errorf(`test_imports must be "transitive" or "direct", got %q`, s)
}

func (t *TestImports) UnmarshalYAML(n *yaml.Node) error {
	m, err := ParseTestImports(n.Value)
	if n.Kind != yaml.ScalarNode || err != nil {
		return fmt.Errorf(`line %d: test_imports must be "transitive" or "direct"`, n.Line)
	}
	*t = m
	return nil
}

// Trigger means: if one of Files changed, also test the Test packages. The
// added packages are not walked through the import graph (one hop).
type Trigger struct {
	// Files are paths relative to the repository root, slash-separated. An
	// entry matches that exact file, or any file under it if it's a
	// directory (a trailing slash is optional).
	Files []string `yaml:"files"`
	Test  Targets  `yaml:"test"`
}

// Targets is either "all" (every package of the module) or a list of
// package patterns relative to the module root: "./pkg/api" for one
// package, "./e2e/..." for a package and everything below it.
type Targets struct {
	All      bool
	Patterns []string
}

func (t *Targets) UnmarshalYAML(n *yaml.Node) error {
	switch {
	case n.Kind == yaml.ScalarNode && n.Value == "all":
		t.All = true
		return nil
	case n.Kind == yaml.SequenceNode:
		return n.Decode(&t.Patterns)
	}
	return fmt.Errorf(`line %d: test must be "all" or a list of package patterns such as [./pkg/api, ./e2e/...]`, n.Line)
}

// Load reads and validates the config file at path. A missing file returns
// an error matching fs.ErrNotExist.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg, err := Parse(bytes.NewReader(data))
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse reads and validates a config. Unknown keys are errors, to catch
// typos such as "trigger:" or "file:". An empty document is a valid, empty
// config.
func Parse(r io.Reader) (Config, error) {
	dec := yaml.NewDecoder(r)
	dec.KnownFields(true)
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, nil
		}
		return Config{}, err
	}
	if err := cfg.normalize(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// normalize validates the config and cleans paths in place, so that
// "./go.mod", "pkg/order/" and "pkg/order" are compared the same way.
func (c *Config) normalize() error {
	for i := range c.Triggers {
		t := &c.Triggers[i]
		where := fmt.Sprintf("triggers[%d]", i)
		if len(t.Files) == 0 {
			return fmt.Errorf("%s: files is empty", where)
		}
		for j, f := range t.Files {
			clean := path.Clean(f)
			if f == "" || path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
				return fmt.Errorf("%s: files[%d] %q must be a path inside the repository, relative to its root", where, j, f)
			}
			t.Files[j] = clean
		}
		if !t.Test.All && len(t.Test.Patterns) == 0 {
			return fmt.Errorf(`%s: test is empty: use "all" or a list of package patterns`, where)
		}
		for j, p := range t.Test.Patterns {
			clean, ok := cleanPattern(p)
			if !ok {
				return fmt.Errorf("%s: test[%d] %q must be a package path relative to the module root, such as ./e2e/... or ./pkg/api", where, j, p)
			}
			t.Test.Patterns[j] = clean
		}
	}
	for kw, patterns := range c.Conditions {
		if !validKeyword(kw) {
			return fmt.Errorf("conditions: keyword %q must be letters, digits, - or _", kw)
		}
		where := "conditions." + kw
		if len(patterns) == 0 {
			return fmt.Errorf("%s is empty: list package patterns such as [./e2e/...]", where)
		}
		for j, p := range patterns {
			clean, ok := cleanPattern(p)
			if !ok {
				return fmt.Errorf("%s[%d] %q must be a package path relative to the module root, such as ./e2e/... or ./pkg/api", where, j, p)
			}
			patterns[j] = clean
		}
	}
	return nil
}

// validKeyword reports whether kw can be a condition keyword: a non-empty
// word of letters, digits, - and _, so that -with can split on commas.
func validKeyword(kw string) bool {
	if kw == "" {
		return false
	}
	for _, r := range kw {
		//nolint:staticcheck // QF1001: "not one of the allowed characters" reads better than De Morgan's form
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

// cleanPattern validates a package pattern and returns it in canonical form:
// "." or "./dir", optionally followed by "/...".
func cleanPattern(p string) (string, bool) {
	if p != "." && !strings.HasPrefix(p, "./") {
		return "", false // e.g. an import path, or "pkg/api" without ./
	}
	dir, recursive := strings.CutSuffix(p, "/...") // "./..." -> ".", true
	dir = path.Clean(dir)
	if dir == ".." || strings.HasPrefix(dir, "../") || strings.Contains(dir, "...") {
		return "", false
	}
	if dir != "." {
		dir = "./" + dir
	}
	if recursive {
		return dir + "/...", true
	}
	return dir, true
}
