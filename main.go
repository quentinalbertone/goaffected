package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/quentinalbertone/goaffected/internal/golist"
)

// errUsage means the command line was invalid; the message and usage have
// already been printed.
var errUsage = errors.New("usage error")

type options struct {
	dir     string
	base    string
	tags    []string
	config  string
	verbose bool
}

func main() {
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
	case errors.Is(err, errUsage):
		os.Exit(2)
	default:
		fmt.Fprintln(os.Stderr, "goaffected:", err)
		os.Exit(1)
	}
}

func parseFlags(args []string, stderr io.Writer) (options, error) {
	var (
		opts options
		tags string
	)
	fs := flag.NewFlagSet("goaffected", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.dir, "C", ".", "run as if started in `dir` (the repository to analyse)")
	fs.StringVar(&opts.base, "base", "main", "git commit or branch to compare against")
	fs.StringVar(&tags, "tags", "", "comma-separated build tags passed to go list")
	fs.StringVar(&opts.config, "config", "", "trigger config file (default: .goaffected.yaml at the repo root, if present)")
	fs.BoolVar(&opts.verbose, "v", false, "print debug logs on stderr")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: goaffected [-base <commit|branch>] [flags]")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, err
		}
		return opts, errUsage // flag already printed the error and usage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected arguments: %v\n", fs.Args())
		fs.Usage()
		return opts, errUsage
	}
	if opts.dir == "" {
		fmt.Fprintln(stderr, "-C must not be empty")
		fs.Usage()
		return opts, errUsage
	}
	if opts.base == "" {
		fmt.Fprintln(stderr, "-base is required")
		fs.Usage()
		return opts, errUsage
	}
	opts.tags = strings.FieldsFunc(tags, func(r rune) bool { return r == ',' || r == ' ' })
	return opts, nil
}

func newLogger(w io.Writer, verbose bool) *slog.Logger {
	level := slog.LevelWarn
	if verbose {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}))
}

func run(args []string, stdout, stderr io.Writer) error {
	opts, err := parseFlags(args, stderr)
	if err != nil {
		return err
	}
	ctx := context.Background()
	log := newLogger(stderr, opts.verbose)
	log.Debug("options", "dir", opts.dir, "base", opts.base, "tags", opts.tags, "config", opts.config)

	// 1. Files changed since base.
	files, err := changedFiles(log, opts.dir, opts.base)
	if err != nil {
		return fmt.Errorf("listing changed files: %w", err)
	}
	log.Debug("changed files", "count", len(files), "files", files)

	// 2. Packages of the module, with their imports.
	modRoot, err := golist.ModuleRoot(ctx, opts.dir)
	if err != nil {
		return err
	}
	pkgs, err := golist.Load(ctx, modRoot, opts.tags)
	if err != nil {
		return fmt.Errorf("loading packages: %w", err)
	}
	for _, p := range pkgs {
		if p.Error != nil {
			log.Warn("package has errors, its imports may be incomplete", "package", p.ImportPath, "error", p.Error)
		}
	}
	log.Debug("packages loaded", "module", modRoot, "count", len(pkgs), "packages", importPaths(pkgs))

	// 3. Changed files -> packages that own them.
	changed := owningPackages(log, files, pkgs)
	log.Debug("changed packages", "count", len(changed), "packages", changed)

	// 4. Walk the reverse import graph from the changed packages.
	affected := walk(log, pkgs, changed)
	log.Debug("affected packages (graph)", "count", len(affected), "packages", affected)

	// 5. Add packages from config triggers (one hop).
	affected, err = applyTriggers(log, opts.config, files, pkgs, affected)
	if err != nil {
		return fmt.Errorf("applying triggers: %w", err)
	}

	return printPackages(stdout, affected)
}

// printPackages writes the sorted, de-duplicated import paths, one per line.
func printPackages(w io.Writer, pkgs []string) error {
	pkgs = slices.Clone(pkgs)
	slices.Sort(pkgs)
	for _, p := range slices.Compact(pkgs) {
		if _, err := fmt.Fprintln(w, p); err != nil {
			return err
		}
	}
	return nil
}

func importPaths(pkgs []golist.Package) []string {
	paths := make([]string, len(pkgs))
	for i, p := range pkgs {
		paths[i] = p.ImportPath
	}
	return paths
}

// --- Stubs -------------------------------------------------------------------
//
// Each stub keeps the pipeline runnable before its stage exists. A later step
// (see PLAN.md) replaces the stub body with a call into the real package.

// TODO(step 3): internal/git.ChangedFiles.
func changedFiles(log *slog.Logger, dir, base string) ([]string, error) {
	log.Debug("not implemented yet: assuming no changed files", "stage", "git")
	return nil, nil
}

// TODO(step 4): internal/affected.OwningPackage. A file is owned by package P
// only if it is directly in P.Dir, under P.Dir/testdata/, or in P.EmbedFiles.
// Anything else (vendor/, .github/, docs/, ...) has no owner.
func owningPackages(log *slog.Logger, files []string, pkgs []golist.Package) []string {
	log.Debug("not implemented yet: no file is mapped to a package", "stage", "owning")
	return nil
}

// TODO(step 4): internal/affected.Walk.
// Until then, only the changed packages themselves are affected.
func walk(log *slog.Logger, pkgs []golist.Package, changed []string) []string {
	log.Debug("not implemented yet: affected = changed packages only", "stage", "walk")
	return changed
}

// TODO(step 6): internal/config.Load + internal/affected.ApplyTriggers.
func applyTriggers(log *slog.Logger, configPath string, files []string, pkgs []golist.Package, affected []string) ([]string, error) {
	log.Debug("not implemented yet: no trigger applied", "stage", "triggers")
	return affected, nil
}
