package gate

import (
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/rules"
	"github.com/Yalton/arc/internal/server"
)

// checkCachedRules runs all approved declarative rules (ast_grep, linter_cmd,
// forbidden_pattern/regex, forbidden_import, required_pattern) from the local
// offline rule bundle cache (.arch/cache/rules-bundle.json).
func checkCachedRules(ctx *Context) ([]Finding, error) {
	if ctx.Changes == nil {
		return nil, nil
	}
	bundle, err := server.LoadCachedRuleBundle(ctx.Root)
	if err != nil {
		return []Finding{{Severity: Warning, Message: "cached rule bundle unreadable: " + err.Error()}}, nil
	}
	if bundle == nil || len(bundle.Rules) == 0 {
		return nil, nil
	}

	var list []rules.Rule
	for _, r := range bundle.Rules {
		if r.Status != "approved" {
			continue
		}
		mode := "block"
		if r.Severity == "warning" {
			mode = "warn"
		}
		list = append(list, rules.Rule{
			ID:        "rule:" + r.ID,
			Title:     r.Title,
			Kind:      rules.RuleKind(r.Kind),
			Mode:      mode,
			Pattern:   r.Pattern,
			Message:   r.Message,
			FileGlob:  r.FileGlob,
			AllowedIn: r.AllowedIn,
			Language:  r.Language,
			Command:   r.Command,
			FromGlob:  r.FromGlob,
			DenyGlob:  r.DenyGlob,
		})
	}
	if len(list) == 0 {
		return nil, nil
	}

	filtered := &gitx.ChangeSet{}
	for _, fc := range ctx.Changes.Files {
		if ctx.Reg != nil && ctx.Reg.IsIgnored(fc.Path) {
			continue
		}
		filtered.Files = append(filtered.Files, fc)
	}

	opts := rules.EvalOptions{
		Root:         ctx.Root,
		Changes:      filtered,
		AllFiles:     ctx.Files,
		Approved:     ctx.Approved,
		RunExternals: true,
		ReadFile:     ctx.ReadFile,
	}
	vs := dropMoved(ctx, filtered, rules.Evaluate(list, opts), list, opts)
	var out []Finding
	for _, v := range vs {
		sev := Error
		if v.Severity == "warning" {
			sev = Warning
		}
		out = append(out, Finding{
			Severity: sev,
			Path:     v.Path,
			Line:     v.Line,
			Entry:    v.RuleID,
			Message:  v.Message,
		})
	}
	return out, nil
}
