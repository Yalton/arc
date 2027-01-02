// Package gate runs arc's deterministic checks against a change set
// (SPEC.md, "arc gate"). Each check lives in its own file.
package gate

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/analyzer"
	"github.com/Yalton/arc/internal/beads"
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

type Severity string

const (
	Error   Severity = "error"
	Warning Severity = "warning"
	Info    Severity = "info" // printed, never counted (e.g. a skipped check)
)

// Finding is one problem a check reports. Entry names the registry entry
// involved, so the agent knows what to edit.
type Finding struct {
	Check    string   `json:"check"`
	Severity Severity `json:"severity"`
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
	Entry    string   `json:"entry,omitempty"`
	Message  string   `json:"message"`
}

func (f Finding) String() string {
	loc := ""
	switch {
	case f.Path != "" && f.Line > 0:
		loc = fmt.Sprintf("%s:%d: ", f.Path, f.Line)
	case f.Path != "":
		loc = f.Path + ": "
	}
	sev := ""
	if f.Severity == Warning || f.Severity == Info {
		sev = string(f.Severity) + ": "
	}
	return fmt.Sprintf("[%s] %s%s%s", f.Check, sev, loc, f.Message)
}

// Context is what every check sees.
type Context struct {
	Root    string
	Reg     *registry.Registry
	Files   []string        // every repository file (registry.RepoFiles)
	Changes *gitx.ChangeSet // the change set; with All, every file as added
	All     bool            // judging the whole tree, not a diff
	Base    bool            // judging a diff against --base (CI on pull requests)
	// Approved is set when a maintainer approved structural registry
	// changes (ARC_APPROVED=1, from the arch-approved label in CI).
	Approved          bool
	Staged            bool                           // file contents come from the index
	BaseReg           *registry.Registry             // registry at the comparison point; nil if none or All
	BaseRev           string                         // commit the change is compared with; "" if none or All
	TileContracts     []beads.TileContract           // optional override for active bead tile contracts (tests)
	AnalyzerOverrides map[string]analyzer.RuleConfig // optional per-analyzer policy overrides (v0.2)
	Now               time.Time
	// Getenv reads the environment for checks that take settings from it
	// (leaks: ARC_LEAKS_CONFIG and the names variable); nil means os.Getenv.
	Getenv func(string) string
	// Progress, when set, receives check timing lines (progress.go): a check
	// still running after SlowCheck, and how long it took. Verbose reports
	// every check's time. Timeout, when positive, bounds the whole run.
	Progress io.Writer
	Verbose  bool
	Timeout  time.Duration

	index *gitx.IndexReader // staged contents, opened on first staged read; Run closes it

	// rawFindings makes --all ignore .arch/baseline.json, so arc baseline
	// --builtin sees every finding it is about to record.
	rawFindings bool
	// rawAnalyzers, when set, receives the analyzer findings with their
	// metrics (arc baseline --builtin records them).
	rawAnalyzers *[]analyzer.Finding
}

// ReadFile returns the content checks should judge for a changed file: the
// staged version with Staged, else the working tree. ok is false for
// anything that is not a regular file (symlinks, submodules, directories)
// or no longer exists.
func (ctx *Context) ReadFile(path string) (data []byte, ok bool, err error) {
	if ctx.Staged {
		return ctx.stagedIndex().File(path)
	}
	return readRegular(filepath.Join(ctx.Root, filepath.FromSlash(path)))
}

// stagedIndex returns the run's reader of staged contents. Analyzers read
// every owned file; one shared reader keeps that to two git processes
// instead of two per file (arc-tv8).
func (ctx *Context) stagedIndex() *gitx.IndexReader {
	if ctx.index == nil {
		ctx.index = gitx.NewIndexReader(ctx.Root)
	}
	return ctx.index
}

func (ctx *Context) closeIndex() {
	if ctx.index != nil {
		_ = ctx.index.Close()
		ctx.index = nil
	}
}

// treeFiles lists the files of the tree being judged: with Staged those in
// the index, so a file that unstaged work adds or deletes does not change
// what the analyzers see (arc-u5q).
func (ctx *Context) treeFiles() ([]string, error) {
	if ctx.Staged {
		return ctx.stagedIndex().Files()
	}
	return ctx.Files, nil
}

func readRegular(p string) ([]byte, bool, error) {
	fi, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false, err
	}
	data, err := os.ReadFile(p)
	return data, err == nil, err
}

// Check is one named check.
type Check struct {
	ID  string
	Run func(*Context) ([]Finding, error)
}

// Checks lists the built-in checks in run order.
var Checks = []Check{
	{"registry", checkRegistry},
	{"placement", checkPlacement},
	{"boundaries", checkBoundaries},
	{"reasons", checkReasons},
	{"approval", checkApproval},
	{"flags", checkFlags},
	{"removals", checkRemovals},
	{"size", checkSize},
	{"baseline", checkBaselineStale},
	{"modules", checkModules},
	{"tile", checkTile},
	{"standards", checkStandards},
	{"analyzers", checkAnalyzers},
	{"leaks", checkLeaks},
	{"rules", checkCachedRules},
	{"drafts", checkDrafts},
}

// Report is the result of a gate run.
type Report struct {
	Checks   []string  `json:"checks"`
	Findings []Finding `json:"findings"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
}

// Run executes the checks named in only (all when empty) and collects
// their findings. The built-in checks are followed by one "checks.<id>"
// check per registry check; "checks" selects all of those. An unknown
// check id is an error. With ctx.Timeout set, Run returns ErrTimeout when
// the deadline passes; the running check is abandoned, not stopped, so the
// caller should exit soon after.
func Run(ctx *Context, only []string) (*Report, error) {
	defer ctx.closeIndex()
	selected, err := selectChecks(append(Checks[:len(Checks):len(Checks)], externalChecks(ctx.Reg)...), only)
	if err != nil {
		return nil, err
	}
	rep := &Report{Findings: []Finding{}}
	var deadline time.Time
	if ctx.Timeout > 0 {
		deadline = time.Now().Add(ctx.Timeout)
	}
	p := newProgress(ctx)
	for _, c := range selected {
		fs, err := p.run(c, deadline)
		if err != nil {
			return nil, err
		}
		rep.Checks = append(rep.Checks, c.ID)
		for _, f := range fs {
			f.Check = c.ID
			if f.Severity == "" {
				f.Severity = Error
			}
			switch f.Severity {
			case Error:
				rep.Errors++
			case Warning:
				rep.Warnings++
			}
			rep.Findings = append(rep.Findings, f)
		}
	}
	return rep, nil
}

func selectChecks(checks []Check, only []string) ([]Check, error) {
	if len(only) == 0 {
		return checks, nil
	}
	want := map[string]bool{}
	for _, id := range only {
		found := false
		for _, c := range checks {
			match := c.ID == id || id == ExternalGroup && strings.HasPrefix(c.ID, ExternalPrefix)
			found = found || match
			want[c.ID] = want[c.ID] || match
		}
		if !found && id != ExternalGroup {
			ids := make([]string, len(checks))
			for i, c := range checks {
				ids[i] = c.ID
			}
			return nil, fmt.Errorf("unknown check %q (known: %s)", id, strings.Join(append(ids, ExternalGroup), ", "))
		}
	}
	var out []Check
	for _, c := range checks {
		if want[c.ID] {
			out = append(out, c)
		}
	}
	return out, nil
}

// CheckIDs returns the ids of all built-in checks.
func CheckIDs() []string {
	ids := make([]string, len(Checks))
	for i, c := range Checks {
		ids[i] = c.ID
	}
	return ids
}

// WholeTree builds a change set that presents every file as added with all
// its lines, so checks judge the whole tree uniformly (gate --all).
// Binary files get no lines.
func WholeTree(root string, files []string) (*gitx.ChangeSet, error) {
	return wholeTree(&Context{Root: root}, files)
}

// UseStagedTree makes ctx judge the whole staged tree: the files and
// contents of the index, whatever the working tree holds on top of them.
func UseStagedTree(ctx *Context) error {
	ctx.Staged = true
	files, err := ctx.treeFiles()
	if err != nil {
		return err
	}
	ctx.Files = files
	ctx.Changes, err = wholeTree(ctx, files)
	return err
}

func wholeTree(ctx *Context, files []string) (*gitx.ChangeSet, error) {
	cs := &gitx.ChangeSet{}
	for _, f := range files {
		data, ok, err := ctx.ReadFile(f)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		fc := gitx.FileChange{Path: f, Status: gitx.Added, Added: gitx.ContentLines(data)}
		cs.Files = append(cs.Files, fc)
	}
	sort.Slice(cs.Files, func(i, j int) bool { return cs.Files[i].Path < cs.Files[j].Path })
	return cs, nil
}
