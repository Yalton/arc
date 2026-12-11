package gate

import (
	"fmt"
	"os"
	"regexp"
	"sort"

	"github.com/Yalton/arc/internal/analyzer"
	"github.com/Yalton/arc/internal/gitx"
)

// checkAnalyzers executes Arc v0.2's pluggable architectural flaw analyzers
// enabled by default (respecting per-analyzer mode/threshold overrides from
// .arch/registry.yaml and verified .arch/cache/policy.json).
func checkAnalyzers(ctx *Context) ([]Finding, error) {
	if ctx.Reg == nil || ctx.Changes == nil {
		return nil, nil
	}
	var changed []string
	changedSet := map[string]bool{}
	changedComps := map[string]bool{}
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Deleted {
			continue
		}
		changed = append(changed, fc.Path)
		changedSet[fc.Path] = true
		if c := ctx.Reg.Owner(fc.Path); c != nil {
			changedComps[c.ID] = true
		}
	}
	if len(changed) == 0 && !ctx.All {
		return nil, nil
	}

	// Merge registry-level analyzer overrides with policy/context overrides (policy wins).
	overrides := map[string]analyzer.RuleConfig{}
	for id, rc := range ctx.Reg.Analyzers {
		overrides[id] = analyzer.RuleConfig{
			Mode:       analyzer.Mode(rc.Mode),
			Thresholds: rc.Thresholds,
			AllowedIn:  rc.AllowedIn,
		}
	}
	for id, ov := range ctx.AnalyzerOverrides {
		overrides[id] = ov
	}

	fs, err := analyzer.Default.RunAll(analyzer.Input{
		Root:         ctx.Root,
		Reg:          ctx.Reg,
		Files:        ctx.Files,
		ChangedFiles: changed,
		ReadFile:     ctx.ReadFile,
	}, overrides, nil)
	if err != nil {
		return nil, err
	}
	if ctx.rawAnalyzers != nil {
		*ctx.rawAnalyzers = fs
	}
	// accepted marks the findings the baseline covers; they are reported
	// as info. Under --all every analyzer is covered; in diff modes only the
	// base-compared ones (below).
	var accepted map[int]bool
	if ctx.All && !ctx.rawFindings {
		accepted = baselinedAnalyzerFindings(ctx.Root, fs, nil)
	}
	// judged marks analyzers whose remaining findings were compared with the
	// base: each is new or worse because of this change, so it is reported
	// even when the component it names is not in the change set (a new
	// importer makes the imported module a hub).
	judged := map[string]bool{}
	if !ctx.All && ctx.BaseRev != "" {
		fs, judged = dropPreExisting(ctx, fs, overrides)
		// What the base comparison leaves of a graph analyzer is new or
		// worse; an owner-approved baseline entry still covers it, as under
		// --all (arc-im0). Per-file analyzers are not excused here.
		if !ctx.rawFindings {
			accepted = baselinedAnalyzerFindings(ctx.Root, fs, judged)
		}
	}

	var out []Finding
	for i, f := range fs {
		// During diff-scoped gate runs, only report findings affecting changed files/components.
		if !ctx.All && !judged[f.AnalyzerID] {
			if f.Path != "" && !changedSet[f.Path] && !changedComps[f.Component] && !changedComps[f.Path] {
				continue
			}
		}
		sev := Warning
		if f.Severity == "error" {
			sev = Error
		} else if f.Severity == "info" {
			sev = Info
		}
		msg := f.Code + ": " + f.Message
		if sev == Error && f.Code == "AUDIT-DEAD" && newInCommit(ctx, f.Component) {
			sev = Warning
			msg += " (new in this commit, so a warning here; the pull-request gate blocks it if nothing uses it by then)"
		}
		if accepted[i] {
			sev, msg = Info, "baselined: "+msg
		}
		out = append(out, Finding{
			Severity: sev,
			Path:     f.Path,
			Line:     f.Line,
			Entry:    f.Code,
			Message:  msg,
		})
	}
	return out, nil
}

// dropPreExisting removes findings of base-compared analyzers that the base
// revision already had at the same or a higher metric, so a change fails
// only for structure it introduces or makes worse (SPEC principle 6,
// arc-8oq). Deleting code from a module that is already a hub passes;
// adding a new importer to it still fails. If the base revision cannot be
// analyzed, every finding is kept. The returned set holds the ids of the
// analyzers that were compared.
func dropPreExisting(ctx *Context, fs []analyzer.Finding, overrides map[string]analyzer.RuleConfig) ([]analyzer.Finding, map[string]bool) {
	ids := analyzer.Default.BaseComparedIDs()
	if len(ids) == 0 {
		return fs, nil
	}
	baseFs, err := analyzer.Default.RunAll(baseInput(ctx), overrides, ids)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arc: warning: analyzers at %s failed (%v); judging analyzer findings without the base\n", ctx.BaseRev, err)
		return fs, nil
	}
	compared := map[string]bool{}
	for _, id := range ids {
		compared[id] = true
	}
	// Each base finding can excuse one current finding with the same key.
	pool := map[string][]float64{}
	for _, f := range baseFs {
		k := findingKey(f)
		pool[k] = append(pool[k], f.Metric)
	}
	for k := range pool {
		sort.Float64s(pool[k])
	}
	var out []analyzer.Finding
	for _, f := range fs {
		if compared[f.AnalyzerID] {
			k := findingKey(f)
			if ms := pool[k]; len(ms) > 0 && ms[len(ms)-1] >= f.Metric {
				// Spend the smallest base metric that still covers f.
				i := sort.SearchFloat64s(ms, f.Metric)
				pool[k] = append(ms[:i:i], ms[i+1:]...)
				continue
			}
			if withinBaseCycle(f, baseFs) {
				continue
			}
		}
		out = append(out, f)
	}
	return out, compared
}

// withinBaseCycle reports whether f is a cycle whose members all sat in one
// cycle at the base revision: a shrunk or split cycle is not new, even when
// its attributed component and member list changed (arc-im0). The base
// cycle is not spent, so each part of a split is excused.
func withinBaseCycle(f analyzer.Finding, baseFs []analyzer.Finding) bool {
	if f.Code != "AUDIT-CYCLES" || len(f.Members) == 0 {
		return false
	}
	for _, b := range baseFs {
		if b.Code != f.Code || b.AnalyzerID != f.AnalyzerID {
			continue
		}
		in := map[string]bool{}
		for _, m := range b.Members {
			in[m] = true
		}
		all := true
		for _, m := range f.Members {
			if !in[m] {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

var digits = regexp.MustCompile(`[0-9.]+`)

// findingKey identifies a finding across revisions: the analyzer, code,
// component, path and the message with its numbers removed (so "fan-in 6"
// and "fan-in 5" match, but fan-in and fan-out do not).
func findingKey(f analyzer.Finding) string {
	return f.AnalyzerID + " | " + f.Code + " | " + f.Component + " | " + f.Path + " | " + digits.ReplaceAllString(f.Message, "#")
}

// baseInput is the analyzer input as of ctx.BaseRev: the current file list
// without added files and with deleted ones, the base registry when there is
// one, and changed files read from the base revision. Unchanged files read
// as they do for the current run, since their content is the same.
func baseInput(ctx *Context) analyzer.Input {
	status := map[string]gitx.Status{}
	for _, fc := range ctx.Changes.Files {
		status[fc.Path] = fc.Status
	}
	var files []string
	for _, f := range ctx.Files {
		if st, ok := status[f]; !ok || st != gitx.Added {
			files = append(files, f)
		}
	}
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Deleted {
			files = append(files, fc.Path)
		}
	}
	sort.Strings(files)
	reg := ctx.Reg
	if ctx.BaseReg != nil {
		reg = ctx.BaseReg
	}
	return analyzer.Input{
		Root:  ctx.Root,
		Reg:   reg,
		Files: files,
		ReadFile: func(path string) ([]byte, bool, error) {
			switch st, ok := status[path]; {
			case !ok:
				return ctx.ReadFile(path)
			case st == gitx.Added:
				return nil, false, nil
			default:
				return gitx.FileAt(ctx.Root, ctx.BaseRev, path)
			}
		},
	}
}

// newInCommit reports whether the pre-commit gate is judging a commit that
// adds every file component owns: a component that new may not have its
// first importer yet, so AUDIT-DEAD warns instead of blocking (arc-m97).
// The pull-request gate (--base) and --all judge it as usual.
func newInCommit(ctx *Context, component string) bool {
	if !ctx.Staged || ctx.Base || ctx.All || component == "" {
		return false
	}
	added := map[string]bool{}
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Added {
			added[fc.Path] = true
		}
	}
	owned := 0
	for _, f := range ctx.Files {
		if c := ctx.Reg.Owner(f); c != nil && c.ID == component {
			if !added[f] {
				return false
			}
			owned++
		}
	}
	return owned > 0
}
