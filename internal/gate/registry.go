package gate

import "github.com/Yalton/arc/internal/registry"

// checkRegistry reports validation problems. The rendered copies are not
// judged: the pre-commit gate rewrites them (audit.RefreshStaged).
func checkRegistry(ctx *Context) ([]Finding, error) {
	problems := ctx.Reg.Validate(ctx.Files)
	registry.SortProblems(problems)
	var out []Finding
	for _, p := range problems {
		out = append(out, Finding{Path: registry.Path, Entry: p.Entry, Message: p.String()})
	}
	return out, nil
}
