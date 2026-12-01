package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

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
				got.verbose != tt.want.verbose || !slices.Equal(got.tags, tt.want.tags) {
				t.Errorf("options = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// The pipeline must run end to end even while some stages are stubs.
func TestRunSkeleton(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := testrepo.New(t, map[string]string{
		"go.mod": "module example.com/proj\n\ngo 1.22\n",
		"a/a.go": "package a\n",
	})
	testrepo.Git(t, root, "switch", "-q", "-c", "feature")
	testrepo.Write(t, root, map[string]string{"a/a.go": "package a // changed\n"})

	var stdout, stderr bytes.Buffer
	if err := run([]string{"-C", root, "-v"}, &stdout, &stderr); err != nil {
		t.Fatalf("run: %v\nstderr:\n%s", err, stderr.String())
	}
	logs := stderr.String()
	if !strings.Contains(logs, "a/a.go") {
		t.Errorf("expected the changed file in the debug logs, got:\n%s", logs)
	}
	if !strings.Contains(logs, "not implemented yet") {
		t.Errorf("expected debug logs for stub stages, got:\n%s", logs)
	}
	// TODO(step 4): expect example.com/proj/a once files are mapped to packages.
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty while stages are stubs", stdout.String())
	}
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
