package gate

import (
	"fmt"
	"sort"
	"strings"
)

// checkBaselineStale never fails. It reports, as info, baseline file
// entries for paths the repository no longer has, and names the command
// that drops them without approval (arc-u6e). Analyzer entries are not
// judged: their keys are not parsed.
func checkBaselineStale(ctx *Context) ([]Finding, error) {
	if ctx.rawFindings || ctx.Files == nil {
		return nil, nil
	}
	base, err := LoadBaseline(ctx.Root)
	if err != nil || base == nil || len(base.Files) == 0 {
		return nil, nil
	}
	have := make(map[string]bool, len(ctx.Files))
	for _, f := range ctx.Files {
		have[f] = true
	}
	var gone []string
	for p := range base.Files {
		if !have[p] {
			gone = append(gone, p)
		}
	}
	if len(gone) == 0 {
		return nil, nil
	}
	sort.Strings(gone)
	shown := gone
	more := ""
	if len(shown) > 3 {
		shown, more = shown[:3], fmt.Sprintf(" and %d more", len(gone)-3)
	}
	return []Finding{{
		Severity: Info,
		Path:     BaselineRelPath,
		Entry:    "baseline",
		Message: fmt.Sprintf("%d baseline entries name files that no longer exist (%s%s); run 'arc baseline --builtin' to drop them (no approval needed)",
			len(gone), strings.Join(shown, ", "), more),
	}}, nil
}

// lowerOnly returns next limited to what needs no approval over old: each
// old file entry lowered field by field to next's value (dropped when all
// reach zero), and each old analyzer entry paired, highest metric first,
// with next's entries of the same key, keeping the lower metric, or dropped
// when next has no partner. Nothing next adds or raises survives.
func lowerOnly(old, next Baseline) Baseline {
	out := Baseline{Version: 1, Files: map[string]FileBaseline{}, Components: old.Components}
	for p, o := range old.Files {
		n := next.Files[p]
		fb := FileBaseline{
			Lines:        min(o.Lines, n.Lines),
			MaxFuncLines: min(o.MaxFuncLines, n.MaxFuncLines),
			FanOut:       min(o.FanOut, n.FanOut),
			Violations:   min(o.Violations, n.Violations),
			Boundaries:   min(o.Boundaries, n.Boundaries),
			Structure:    min(o.Structure, n.Structure),
		}
		if fb != (FileBaseline{}) {
			out.Files[p] = fb
		}
	}
	desc := func(es []AnalyzerBaseline) map[string][]float64 {
		m := map[string][]float64{}
		for _, e := range es {
			m[e.Key] = append(m[e.Key], e.Metric)
		}
		for k := range m {
			sort.Sort(sort.Reverse(sort.Float64Slice(m[k])))
		}
		return m
	}
	oldBy, nextBy := desc(old.Analyzers), desc(next.Analyzers)
	for k, oms := range oldBy {
		nms := nextBy[k]
		for i, om := range oms {
			if i < len(nms) {
				out.Analyzers = append(out.Analyzers, AnalyzerBaseline{Key: k, Metric: min(om, nms[i])})
			}
		}
	}
	sort.Slice(out.Analyzers, func(i, j int) bool {
		a, b := out.Analyzers[i], out.Analyzers[j]
		if a.Key != b.Key {
			return a.Key < b.Key
		}
		return a.Metric < b.Metric
	})
	return out
}
