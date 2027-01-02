package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/analyzer"
	"github.com/Yalton/arc/internal/audit"
	"github.com/Yalton/arc/internal/gate"
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

// stringList is a repeatable, comma-separable flag.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error {
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			*s = append(*s, x)
		}
	}
	return nil
}

func runGate(out *output, args []string) int {
	fs := flag.NewFlagSet("gate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	base := fs.String("base", "", "judge the diff from merge-base(ref, HEAD) to HEAD")
	staged := fs.Bool("staged", false, "judge the staged changes")
	all := fs.Bool("all", false, "judge the whole tree")
	verbose := fs.Bool("verbose", false, "print every check's run time on stderr")
	timeout := fs.Duration("timeout", 0, "give up after this long (e.g. 2m); 0 means no limit")
	var only stringList
	fs.Var(&only, "only", "run only these checks (repeatable)")
	if err := fs.Parse(args); err != nil {
		return out.fail(exitUsage, "gate: "+err.Error())
	}
	if fs.NArg() > 0 {
		return out.fail(exitUsage, "gate: unexpected arguments: "+strings.Join(fs.Args(), " ")+
			"; gate judges the change set (use arc place/brief for paths)")
	}
	modes := 0
	for _, on := range []bool{*base != "", *staged, *all} {
		if on {
			modes++
		}
	}
	if *timeout < 0 {
		return out.fail(exitUsage, "gate: --timeout must not be negative")
	}
	if modes > 1 {
		return out.fail(exitUsage, "gate: use at most one of --base <ref>, --staged, --all")
	}

	r, err := openRepo()
	if err != nil {
		return out.fail(exitUsage, err.Error())
	}
	overrides, err := loadPolicyOverrides(r.root, r.reg)
	if err != nil {
		return out.fail(exitUsage, "gate: "+err.Error())
	}
	ctx := gateContext(r, overrides)
	ctx.All, ctx.Staged, ctx.Base = *all, *staged, *base != ""
	ctx.Verbose, ctx.Timeout = *verbose, *timeout
	baseRev := "HEAD" // where the registry is compared from (reasons check)
	switch {
	case *base != "":
		ctx.Changes, err = gitx.BaseChangeSet(r.root, *base)
		if err == nil {
			baseRev, err = gitx.MergeBase(r.root, *base)
		}
	case *staged:
		ctx.Changes, err = stagedChanges(r.root, len(only) == 0 || slices.Contains(only, "registry"))
	case *all:
		ctx.Changes, err = gate.WholeTree(r.root, r.files)
	default:
		ctx.Changes, err = gitx.WorkingChangeSet(r.root)
	}
	if err == nil && !*all {
		ctx.BaseReg, err = baseRegistry(r.root, baseRev)
		if gitx.HasHead(r.root) {
			ctx.BaseRev = baseRev
		}
	}
	if err != nil {
		return out.fail(exitUsage, "gate: "+err.Error())
	}

	rep, err := gate.Run(ctx, only)
	if err != nil {
		return out.fail(exitUsage, "gate: "+err.Error())
	}
	var b strings.Builder
	findings := rep.Findings
	if *all {
		// A whole-tree run is a review: defects before bookkeeping (arc-7ni).
		findings = gate.ReviewOrder(findings)
	}
	for _, f := range findings {
		b.WriteString(f.String() + "\n")
	}
	if rep.Errors == 0 && rep.Warnings == 0 {
		b.WriteString("gate: ok")
	} else {
		fmt.Fprintf(&b, "gate: %d error(s), %d warning(s)", rep.Errors, rep.Warnings)
		if *all {
			fmt.Fprintf(&b, " (%s)", gate.CheckSummary(rep.Findings))
		}
	}
	out.result(b.String(), rep)
	if rep.Errors > 0 {
		return exitViolations
	}
	return exitOK
}

// stagedChanges returns the staged change set. With refresh, a commit that
// changes anything first gets the current generated blocks of ARCHITECTURE.md
// and the LikeC4 map; a line on stderr names the files this rewrote.
func stagedChanges(root string, refresh bool) (*gitx.ChangeSet, error) {
	cs, err := gitx.StagedChangeSet(root)
	if err != nil || !refresh || len(cs.Files) == 0 {
		return cs, err
	}
	changed, notes, err := audit.RefreshStaged(root)
	for _, n := range notes {
		fmt.Fprintf(os.Stderr, "arc gate: %s\n", n)
	}
	if err != nil || len(changed) == 0 {
		return cs, err
	}
	fmt.Fprintf(os.Stderr, "arc gate: refreshed and staged %s\n", strings.Join(changed, ", "))
	// 'git commit <paths>' commits from a temporary index, so the normal one
	// does not get the refreshed copies.
	if strings.HasPrefix(filepath.Base(os.Getenv("GIT_INDEX_FILE")), "next-index") {
		fmt.Fprintf(os.Stderr, "arc gate: this commit names its paths, so git still has the old copies staged; afterwards run: git add %s\n", strings.Join(changed, " "))
	}
	return gitx.StagedChangeSet(root)
}

// gateContext returns the gate context for r shared by every mode; the
// caller sets the mode and the change set.
func gateContext(r *repo, overrides map[string]analyzer.RuleConfig) *gate.Context {
	return &gate.Context{
		Root: r.root, Reg: r.reg, Files: r.files,
		Approved: os.Getenv(gate.ApprovedEnv) == "1", Now: time.Now().UTC(),
		AnalyzerOverrides: overrides,
		Progress:          os.Stderr,
	}
}

// baseRegistry loads the registry as of rev, or nil when rev has none
// (the change adopts arc) or the repository has no commits.
func baseRegistry(root, rev string) (*registry.Registry, error) {
	data, ok, err := gitx.FileAt(root, rev, registry.Path)
	if err != nil || !ok {
		return nil, err
	}
	reg, err := registry.Parse(data)
	if err != nil {
		// An unreadable old registry must not block today's change; the
		// reasons check then judges nothing as added.
		fmt.Fprintf(os.Stderr, "arc: warning: registry at %s unreadable (%v); skipping reasons check\n", rev, err)
		return nil, nil
	}
	return reg, nil
}
