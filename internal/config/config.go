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
	Triggers []Trigger `yaml:"triggers"`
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
	return nil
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
