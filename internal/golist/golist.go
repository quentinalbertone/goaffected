// Package golist loads the packages of a Go module, with their imports, by
// running `go list -json`.
package golist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Package is the subset of `go list -json` output used by goaffected.
type Package struct {
	ImportPath   string
	Name         string
	Dir          string // absolute path
	Standard     bool
	Module       *Module
	Imports      []string
	TestImports  []string // imports of package-internal _test.go files
	XTestImports []string // imports of external (package foo_test) _test.go files
	EmbedFiles   []string // files matched by //go:embed, relative to Dir
	Error        *PackageError
}

type Module struct {
	Path string
	Dir  string
	// Main is true for the module go list runs in (the one whose go.mod is
	// used), false for dependencies (module cache or vendor/). In a go.work
	// workspace, every workspace module is Main.
	Main bool
}

type PackageError struct {
	Pos string
	Err string
}

func (e *PackageError) Error() string {
	if e.Pos == "" {
		return e.Err
	}
	return e.Pos + ": " + e.Err
}

// fields limits `go list` output to what Package decodes.
const fields = "ImportPath,Name,Dir,Standard,Module,Imports,TestImports,XTestImports,EmbedFiles,Error"

// ErrNoModule is returned when the directory is not inside a Go module.
var ErrNoModule = errors.New("not inside a Go module (no go.mod found)")

// ModuleRoot returns the directory of the go.mod that governs dir, with
// symlinks resolved.
//
// go reports paths as reached (through a symlink if dir is one) while git
// resolves them. Running Load in the resolved directory makes package dirs
// match the paths of changed files; otherwise no file would find its package.
func ModuleRoot(ctx context.Context, dir string) (string, error) {
	out, err := goCmd(ctx, dir, "env", "GOMOD")
	if err != nil {
		return "", err
	}
	gomod := strings.TrimSpace(string(out))
	if gomod == "" || gomod == os.DevNull {
		return "", ErrNoModule
	}
	return filepath.EvalSymlinks(filepath.Dir(gomod))
}

// Load runs `go list -e -json ./...` in dir (which should be the module root)
// and returns the packages of the main module.
//
// Packages that fail to load are still returned, with Error set. Packages
// whose files are all excluded by build constraints are not returned at all:
// pass the matching tags to include them.
func Load(ctx context.Context, dir string, tags []string) ([]Package, error) {
	args := []string{"list", "-e", "-json=" + fields}
	if len(tags) > 0 {
		args = append(args, "-tags="+strings.Join(tags, ","))
	}
	args = append(args, "./...")

	out, err := goCmd(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	pkgs, err := decode(bytes.NewReader(out))
	if err != nil {
		return nil, fmt.Errorf("decoding go list output: %w", err)
	}
	return mainModuleOnly(pkgs), nil
}

// decode reads the stream of JSON objects printed by `go list -json`
// (concatenated objects, not a JSON array).
func decode(r io.Reader) ([]Package, error) {
	var pkgs []Package
	dec := json.NewDecoder(r)
	for dec.More() {
		var p Package
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

func mainModuleOnly(pkgs []Package) []Package {
	var out []Package
	for _, p := range pkgs {
		if p.Standard || p.Module == nil || !p.Module.Main {
			continue
		}
		out = append(out, p)
	}
	return out
}

func goCmd(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
