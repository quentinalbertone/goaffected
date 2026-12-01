package golist

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDecodeStream(t *testing.T) {
	// go list prints concatenated objects, not an array.
	in := `{"ImportPath": "x/a", "Module": {"Path": "x", "Main": true}}
{"ImportPath": "x/b", "Imports": ["x/a"], "Error": {"Pos": "b.go:1", "Err": "boom"}}`
	pkgs, err := decode(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("got %d packages, want 2", len(pkgs))
	}
	if !pkgs[0].Module.Main || pkgs[1].Imports[0] != "x/a" || pkgs[1].Error.Error() != "b.go:1: boom" {
		t.Errorf("unexpected decode result: %+v", pkgs)
	}
}

func TestMainModuleOnly(t *testing.T) {
	pkgs := []Package{
		{ImportPath: "fmt", Standard: true},
		{ImportPath: "dep/x", Module: &Module{Path: "dep"}},
		{ImportPath: "nomod"},
		{ImportPath: "x/a", Module: &Module{Path: "x", Main: true}},
	}
	got := mainModuleOnly(pkgs)
	if len(got) != 1 || got[0].ImportPath != "x/a" {
		t.Errorf("got %+v, want only x/a", got)
	}
}

// writeModule creates a module example.com/proj:
//
//	a/                  a.go, testdata/x.json, embed.go embeds templates/t.tmpl
//	b/                  imports a; b_test.go imports c; x_test.go (package b_test) imports b
//	c/
//	e2e/featurea/       //go:build e2e, imports a
func writeModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.mod":             "module example.com/proj\n\ngo 1.22\n",
		"a/a.go":             "package a\n\nfunc A() {}\n",
		"a/testdata/x.json":  "{}\n",
		"a/embed.go":         "package a\n\nimport \"embed\"\n\n//go:embed templates/*.tmpl\nvar T embed.FS\n",
		"a/templates/t.tmpl": "hello\n",
		"b/b.go":             "package b\n\nimport \"example.com/proj/a\"\n\nfunc B() { a.A() }\n",
		"b/b_test.go":        "package b\n\nimport _ \"example.com/proj/c\"\n",
		"b/x_test.go":        "package b_test\n\nimport _ \"example.com/proj/b\"\n",
		"c/c.go":             "package c\n",
		"e2e/featurea/f.go":  "//go:build e2e\n\npackage featurea\n\nimport _ \"example.com/proj/a\"\n",
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func byPath(pkgs []Package) map[string]Package {
	m := map[string]Package{}
	for _, p := range pkgs {
		m[p.ImportPath] = p
	}
	return m
}

func TestLoad(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := writeModule(t)
	ctx := context.Background()

	pkgs, err := Load(ctx, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := byPath(pkgs)
	want := []string{"example.com/proj/a", "example.com/proj/b", "example.com/proj/c"}
	if paths := slices.Sorted(maps.Keys(got)); !slices.Equal(paths, want) {
		t.Fatalf("packages = %v, want %v (e2e is excluded without tags)", paths, want)
	}

	if a := got["example.com/proj/a"]; !slices.Equal(a.EmbedFiles, []string{"templates/t.tmpl"}) {
		t.Errorf("a.EmbedFiles = %v, want [templates/t.tmpl]", a.EmbedFiles)
	}

	b := got["example.com/proj/b"]
	if b.Dir != filepath.Join(root, "b") {
		t.Errorf("b.Dir = %q, want %q", b.Dir, filepath.Join(root, "b"))
	}
	if !slices.Contains(b.Imports, "example.com/proj/a") {
		t.Errorf("b.Imports = %v, want example.com/proj/a", b.Imports)
	}
	if !slices.Contains(b.TestImports, "example.com/proj/c") {
		t.Errorf("b.TestImports = %v, want example.com/proj/c", b.TestImports)
	}
	if !slices.Contains(b.XTestImports, "example.com/proj/b") {
		t.Errorf("b.XTestImports = %v, want example.com/proj/b", b.XTestImports)
	}

	// With the tag, the e2e package appears.
	pkgs, err = Load(ctx, root, []string{"e2e"})
	if err != nil {
		t.Fatal(err)
	}
	e2e, ok := byPath(pkgs)["example.com/proj/e2e/featurea"]
	if !ok {
		t.Fatal("e2e/featurea missing with -tags e2e")
	}
	if !slices.Contains(e2e.Imports, "example.com/proj/a") {
		t.Errorf("e2e.Imports = %v, want example.com/proj/a", e2e.Imports)
	}
}

func TestModuleRoot(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := writeModule(t)
	ctx := context.Background()

	got, err := ModuleRoot(ctx, filepath.Join(root, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if got != root {
		t.Errorf("ModuleRoot = %q, want %q", got, root)
	}

	// t.TempDir is outside any module (unless the tmp dir sits under one).
	if _, err := ModuleRoot(ctx, t.TempDir()); !errors.Is(err, ErrNoModule) {
		t.Errorf("ModuleRoot outside a module: err = %v, want ErrNoModule", err)
	}
}
