package gate

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/Yalton/arc/internal/analyzer"
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

// BuiltinBaselineResult is what arc baseline --builtin recorded, or would
// record when Raised is non-empty and the run was not approved.
type BuiltinBaselineResult struct {
	Path      string   `json:"path"`
	Written   bool     `json:"written"`
	Files     int      `json:"files"`     // files with a ceiling
	Analyzers int      `json:"analyzers"` // accepted analyzer findings
	Raised    []string `json:"raised,omitempty"`
	Lowered   []string `json:"lowered,omitempty"`
	// Pending is set when entries to add or raise await approval; what
	// lowers or drops entries was still written when Written is set.
	Pending bool `json:"pending_approval,omitempty"`
}

// BuiltinBaselineChecks are the checks arc baseline --builtin records.
var BuiltinBaselineChecks = []string{"size", "standards", "boundaries", "structure", "analyzers"}

// RecordBuiltinBaseline records the whole tree's legacy findings of the
// size, standards, boundaries, structure and analyzers checks in .arch/baseline.json:
// per file, the line count and longest function when over the limits and the
// numbers of standards, boundaries and structure errors; per analyzer finding (error or
// warning), its key and metric. gate --all then reports those as info and
// fails only what grows past them. only, when not empty, limits recording to
// those checks; entries of the others are kept as they are. Entries that
// would be added or raised need ctx.Approved; lowering a ceiling or dropping
// a fixed entry never does, and is written even while additions wait. ctx must be an --all context (Changes from
// WholeTree).
func RecordBuiltinBaseline(ctx *Context, only []string) (*BuiltinBaselineResult, error) {
	want := map[string]bool{}
	for _, id := range only {
		if !slices.Contains(BuiltinBaselineChecks, id) {
			return nil, fmt.Errorf("unknown check %q for --builtin (known: %s)", id, strings.Join(BuiltinBaselineChecks, ", "))
		}
		want[id] = true
	}
	records := func(id string) bool { return len(want) == 0 || want[id] }

	old, err := LoadBaseline(ctx.Root)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", BaselineRelPath, err)
	}
	if old == nil {
		old = &Baseline{}
	}
	ctx.rawFindings = true
	defer func() { ctx.rawFindings, ctx.rawAnalyzers = false, nil }()

	// Start from the old entries of the checks not being recorded.
	next := Baseline{Version: 1, Files: map[string]FileBaseline{}, Components: old.Components}
	for p, o := range old.Files {
		var fb FileBaseline
		if !records("size") {
			fb.Lines, fb.MaxFuncLines = o.Lines, o.MaxFuncLines
		}
		if !records("standards") {
			fb.Violations = o.Violations
		}
		if !records("boundaries") {
			fb.Boundaries = o.Boundaries
		}
		if !records("structure") {
			fb.Structure = o.Structure
		}
		fb.FanOut = o.FanOut // not recorded by --builtin; kept as is
		if fb != (FileBaseline{}) {
			next.Files[p] = fb
		}
	}
	if !records("analyzers") {
		next.Analyzers = old.Analyzers
	}

	if records("size") {
		if err := recordSize(ctx, next.Files); err != nil {
			return nil, err
		}
	}
	count := func(check func(*Context) ([]Finding, error), field func(*FileBaseline) *int) error {
		fs, err := check(ctx)
		if err != nil {
			return err
		}
		for _, f := range fs {
			if isError(f) && f.Path != "" {
				fb := next.Files[f.Path]
				*field(&fb)++
				next.Files[f.Path] = fb
			}
		}
		return nil
	}
	if records("standards") {
		if err := count(checkStandards, func(fb *FileBaseline) *int { return &fb.Violations }); err != nil {
			return nil, err
		}
	}
	if records("boundaries") {
		if err := count(checkBoundaries, func(fb *FileBaseline) *int { return &fb.Boundaries }); err != nil {
			return nil, err
		}
	}
	if records("structure") {
		if err := count(checkStructure, func(fb *FileBaseline) *int { return &fb.Structure }); err != nil {
			return nil, err
		}
	}
	if records("analyzers") {
		var raw []analyzer.Finding
		ctx.rawAnalyzers = &raw
		if _, err := checkAnalyzers(ctx); err != nil {
			return nil, err
		}
		for _, f := range raw {
			if f.Severity == "error" || f.Severity == "warning" {
				next.Analyzers = append(next.Analyzers, AnalyzerBaseline{Key: findingKey(f), Metric: f.Metric})
			}
		}
		sort.Slice(next.Analyzers, func(i, j int) bool {
			a, b := next.Analyzers[i], next.Analyzers[j]
			if a.Key != b.Key {
				return a.Key < b.Key
			}
			return a.Metric < b.Metric
		})
	}

	res := &BuiltinBaselineResult{Path: BaselineRelPath, Files: len(next.Files), Analyzers: len(next.Analyzers)}
	res.Raised, res.Lowered = compareBaselines(*old, next)
	if len(res.Raised) > 0 && !ctx.Approved {
		// Write what needs no approval, so stale and lowered entries do not
		// wait on unrelated new findings (arc-u6e).
		res.Pending = true
		if len(res.Lowered) == 0 {
			return res, nil
		}
		safe := lowerOnly(*old, next)
		if err := SaveBaseline(ctx.Root, safe); err != nil {
			return nil, err
		}
		res.Written, res.Files, res.Analyzers = true, len(safe.Files), len(safe.Analyzers)
		return res, nil
	}
	if len(res.Raised) == 0 && len(res.Lowered) == 0 && old.Version != 0 {
		return res, nil // unchanged
	}
	if err := SaveBaseline(ctx.Root, next); err != nil {
		return nil, err
	}
	res.Written = true
	return res, nil
}

// recordSize sets the line and function ceilings of every file over the
// size limits.
func recordSize(ctx *Context, files map[string]FileBaseline) error {
	lim := ctx.Reg.Limits
	for _, fc := range ctx.Changes.Files {
		if fc.Status == gitx.Deleted || ctx.Reg.IsIgnored(fc.Path) || registry.IsNotSource(fc.Path) {
			continue
		}
		lines, spans, ok, err := sizeMetrics(ctx, fc.Path)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		fb := files[fc.Path]
		if lim.FileLines > 0 && lines > lim.FileLines {
			fb.Lines = lines
		}
		if m := maxSpanLines(spans); lim.FunctionLines > 0 && m > lim.FunctionLines {
			fb.MaxFuncLines = m
		}
		if fb != (FileBaseline{}) {
			files[fc.Path] = fb
		}
	}
	return nil
}

// compareBaselines lists, as readable lines, the entries next adds or raises
// over old and the ones it lowers or drops.
func compareBaselines(old, next Baseline) (raised, lowered []string) {
	metric := func(name string, o, n int, path string) {
		switch {
		case n > o:
			raised = append(raised, fmt.Sprintf("%s: %s %d (was %d)", path, name, n, o))
		case n < o:
			lowered = append(lowered, fmt.Sprintf("%s: %s %d (was %d)", path, name, n, o))
		}
	}
	paths := map[string]bool{}
	for p := range old.Files {
		paths[p] = true
	}
	for p := range next.Files {
		paths[p] = true
	}
	sorted := make([]string, 0, len(paths))
	for p := range paths {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	for _, p := range sorted {
		o, n := old.Files[p], next.Files[p]
		metric("lines", o.Lines, n.Lines, p)
		metric("max function lines", o.MaxFuncLines, n.MaxFuncLines, p)
		metric("standards errors", o.Violations, n.Violations, p)
		metric("boundaries errors", o.Boundaries, n.Boundaries, p)
		metric("structure errors", o.Structure, n.Structure, p)
	}
	oldPool := newMetricPool(old.Analyzers)
	for _, a := range next.Analyzers {
		if !oldPool.spend(a.Key, a.Metric) {
			raised = append(raised, fmt.Sprintf("analyzer %s (metric %g)", a.Key, a.Metric))
		}
	}
	nextPool := newMetricPool(next.Analyzers)
	for _, a := range old.Analyzers {
		if !nextPool.spend(a.Key, a.Metric) {
			lowered = append(lowered, fmt.Sprintf("analyzer %s (metric %g)", a.Key, a.Metric))
		}
	}
	return raised, lowered
}

// isError reports whether f fails the gate; Run treats an unset severity
// as an error.
func isError(f Finding) bool {
	return f.Severity == Error || f.Severity == ""
}

// applyFileCountBaseline turns a baselined file's errors of one check
// (standards, boundaries or structure; recorded picks the count) into info while the
// file has no more of them than its recorded count; a file over its count
// keeps them all as errors, since --all cannot tell which line is new.
func applyFileCountBaseline(ctx *Context, fs []Finding, recorded func(FileBaseline) int) []Finding {
	base, err := LoadBaseline(ctx.Root)
	if err != nil || base == nil || len(base.Files) == 0 {
		return fs
	}
	count := map[string]int{}
	for _, f := range fs {
		if isError(f) {
			count[f.Path]++
		}
	}
	for i, f := range fs {
		ceiling := recorded(base.Files[f.Path])
		if isError(f) && ceiling > 0 && count[f.Path] <= ceiling {
			fs[i].Severity = Info
			fs[i].Message = fmt.Sprintf("baselined (%d of %d in this file): %s", count[f.Path], ceiling, f.Message)
		}
	}
	return fs
}

// baselinedAnalyzerFindings returns the indexes of the analyzer findings the
// baseline covers: one recorded entry with the same key and a metric at
// least as high excuses one finding. A non-nil only limits it to findings
// of those analyzers.
func baselinedAnalyzerFindings(root string, fs []analyzer.Finding, only map[string]bool) map[int]bool {
	base, err := LoadBaseline(root)
	if err != nil || base == nil || len(base.Analyzers) == 0 {
		return nil
	}
	pool := newMetricPool(base.Analyzers)
	out := map[int]bool{}
	for i, f := range fs {
		if only != nil && !only[f.AnalyzerID] {
			continue
		}
		if pool.spend(findingKey(f), f.Metric) {
			out[i] = true
		}
	}
	return out
}

// metricPool holds recorded metrics per finding key; each can excuse one
// finding whose metric is at or below it.
type metricPool map[string][]float64

func newMetricPool(entries []AnalyzerBaseline) metricPool {
	p := metricPool{}
	for _, e := range entries {
		p[e.Key] = append(p[e.Key], e.Metric)
	}
	for k := range p {
		sort.Float64s(p[k])
	}
	return p
}

// spend uses the smallest recorded metric for key that still covers metric,
// and reports whether there was one.
func (p metricPool) spend(key string, metric float64) bool {
	ms := p[key]
	i := sort.SearchFloat64s(ms, metric)
	if i == len(ms) {
		return false
	}
	p[key] = append(ms[:i:i], ms[i+1:]...)
	return true
}
