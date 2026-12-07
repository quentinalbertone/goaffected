package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quentinalbertone/goaffected/internal/affected"
	"github.com/quentinalbertone/goaffected/internal/config"
	"github.com/quentinalbertone/goaffected/internal/git"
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
	// testImports is the -test-imports flag; empty means "use the config,
	// else transitive".
	testImports config.TestImports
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
		opts        options
		tags        string
		testImports string
	)
	fs := flag.NewFlagSet("goaffected", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.dir, "C", ".", "run as if started in `dir` (the repository to analyse)")
	fs.StringVar(&opts.base, "base", "main", "git commit or branch to compare against")
	fs.StringVar(&tags, "tags", "", "comma-separated build tags passed to go list")
	fs.StringVar(&opts.config, "config", "", "config `file`, relative to the current directory (default: .goaffected.yaml at the repo root, if present)")
	fs.StringVar(&testImports, "test-imports", "", "`mode` for test imports, transitive or direct: how far changes travel through _test.go imports (default: test_imports from the config, else transitive)")
	fs.BoolVar(&opts.verbose, "v", false, "print debug logs on stderr")
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "Usage: goaffected [-base <commit|branch>] [flags]")
		fs.PrintDefaults()
	}
	// usageError prints msg and the usage on stderr. Write errors are
	// ignored: there is nowhere left to report them.
	usageError := func(msg string) error {
		_, _ = fmt.Fprintln(stderr, msg)
		fs.Usage()
		return errUsage
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return opts, err
		}
		return opts, errUsage // flag already printed the error and usage
	}
	if fs.NArg() > 0 {
		return opts, usageError(fmt.Sprintf("unexpected arguments: %v", fs.Args()))
	}
	if opts.dir == "" {
		return opts, usageError("-C must not be empty")
	}
	if opts.base == "" {
		return opts, usageError("-base is required")
	}
	if testImports != "" {
		mode, err := config.ParseTestImports(testImports)
		if err != nil {
			return opts, usageError("-test-imports: " + err.Error())
		}
		opts.testImports = mode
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
	log.Debug("options", "dir", opts.dir, "base", opts.base, "tags", opts.tags, "config", opts.config, "test-imports", opts.testImports)

	// 1. Files changed since base.
	repoRoot, err := git.RepoRoot(ctx, opts.dir)
	if err != nil {
		return err
	}
	cfg, cfgPath, err := loadConfig(log, opts.config, repoRoot)
	if err != nil {
		return fmt.Errorf("loading config: %w", err)
	}
	files, err := git.ChangedFiles(ctx, repoRoot, opts.base)
	if err != nil {
		return fmt.Errorf("listing changed files: %w", err)
	}
	log.Debug("changed files", "repo", repoRoot, "count", len(files), "files", files)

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
	code, testOnly, unowned := affected.NewOwners(pkgs).Packages(files)
	log.Debug("changed packages: code (importers affected)", "count", len(code), "packages", code)
	log.Debug("changed packages: tests or test inputs only (importers not affected)", "count", len(testOnly), "packages", testOnly)
	log.Debug("files with no owner (ignored unless a trigger matches)", "count", len(unowned), "files", unowned)
	warnUnowned(log, modRoot, unowned)

	// 4. Walk the reverse import graph from the packages whose code changed.
	mode := testImportsMode(opts.testImports, cfg.TestImports)
	log.Debug("test imports", "mode", mode)
	affectedPkgs := affected.Walk(affected.ReverseGraph(pkgs), code, mode)
	affectedPkgs = append(affectedPkgs, testOnly...)
	log.Debug("affected packages (graph)", "count", len(affectedPkgs), "packages", affectedPkgs)

	// 5. Add packages from config triggers (one hop: not walked).
	for _, f := range affected.ApplyTriggers(cfg.Triggers, repoRoot, modRoot, files, pkgs) {
		trigger := fmt.Sprintf("triggers[%d]", f.Index)
		log.Debug("trigger fired", "config", cfgPath, "trigger", trigger, "files", f.Files, "packages", f.Packages)
		for _, pattern := range f.Unknown {
			log.Warn("trigger pattern matches no package (typo, or excluded by build tags: see -tags)", "config", cfgPath, "trigger", trigger, "pattern", pattern)
		}
		affectedPkgs = append(affectedPkgs, f.Packages...)
	}

	return printPackages(stdout, affectedPkgs)
}

// testImportsMode picks the -test-imports flag, else the config's
// test_imports, else transitive.
func testImportsMode(flagMode, cfgMode config.TestImports) config.TestImports {
	switch {
	case flagMode != "":
		return flagMode
	case cfgMode != "":
		return cfgMode
	}
	return config.TestImportsTransitive
}

// loadConfig loads the -config file, or else .goaffected.yaml at the repo root
// if it exists. No config means no triggers. The -config path is used as
// given: relative to the current directory, not to -C, so a config kept
// outside the repository (/tmp, another checkout) works.
func loadConfig(log *slog.Logger, flagPath, repoRoot string) (config.Config, string, error) {
	if flagPath == "" {
		path := filepath.Join(repoRoot, config.DefaultFile)
		cfg, err := config.Load(path)
		if errors.Is(err, fs.ErrNotExist) {
			log.Debug("no config file, no triggers", "path", path)
			return config.Config{}, "", nil
		}
		if err == nil {
			log.Debug("config loaded", "path", path, "triggers", len(cfg.Triggers))
		}
		return cfg, path, err
	}
	cfg, err := config.Load(flagPath)
	if err == nil {
		log.Debug("config loaded", "path", flagPath, "triggers", len(cfg.Triggers))
	}
	return cfg, flagPath, err
}

// warnUnowned flags unowned files that probably should have been analysed:
// files in a nested module (one warning per module), and .go files that are
// in no loaded package. vendor/ is expected to be unowned, and so are files
// outside the module (with -C <nested module>, the parent module's changes):
// another goaffected run covers them.
func warnUnowned(log *slog.Logger, modRoot string, unowned []string) {
	nested := map[string]int{} // nested module dir -> changed files
	outside := 0
	for _, f := range unowned {
		if !strings.HasPrefix(f, modRoot+string(filepath.Separator)) {
			outside++
			continue
		}
		if inVendor(modRoot, f) {
			continue
		}
		if mod, ok := nestedModule(modRoot, f); ok {
			nested[mod]++
			continue
		}
		if filepath.Ext(f) == ".go" {
			log.Warn("changed Go file is not in any loaded package (deleted package, or excluded by build tags: see -tags)", "file", f)
		}
	}
	for _, mod := range slices.Sorted(maps.Keys(nested)) {
		log.Warn("changes in a nested Go module are not analysed (multi-module is not supported yet)", "module", mod, "files", nested[mod])
	}
	if outside > 0 {
		log.Debug("changes outside the analysed module are ignored", "module", modRoot, "files", outside)
	}
}

// inVendor reports whether file is under the module's vendor/ directory.
func inVendor(modRoot, file string) bool {
	rel, err := filepath.Rel(modRoot, file)
	return err == nil && strings.HasPrefix(filepath.ToSlash(rel), "vendor/")
}

// nestedModule returns the directory of the closest go.mod between file and
// modRoot (excluded), if any: file then belongs to another module.
func nestedModule(modRoot, file string) (string, bool) {
	for d := filepath.Dir(file); strings.HasPrefix(d, modRoot+string(filepath.Separator)); d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, true
		}
	}
	return "", false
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
