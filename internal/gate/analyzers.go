package gate

import (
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

	var out []Finding
	for _, f := range fs {
		// During diff-scoped gate runs, only report findings affecting changed files/components.
		if !ctx.All {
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
		out = append(out, Finding{
			Severity: sev,
			Path:     f.Path,
			Line:     f.Line,
			Entry:    f.Code,
			Message:  f.Code + ": " + f.Message,
		})
	}
	return out, nil
}
