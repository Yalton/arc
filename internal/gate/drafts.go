package gate

import (
	"strings"

	"github.com/Yalton/arc/internal/registry"
)

// checkDrafts warns about concepts proposed by 'arc init --scan' that are
// still drafts. In diff modes it warns only when the change touches the
// registry or a file a draft owns, so the warning does not repeat on every
// unrelated commit (arc-fkf); --all lists every draft.
func checkDrafts(ctx *Context) ([]Finding, error) {
	drafts := map[string]bool{}
	for _, c := range ctx.Reg.Concepts {
		if c.Draft {
			drafts[c.ID] = true
		}
	}
	if len(drafts) == 0 {
		return nil, nil
	}
	var ids []string
	if ctx.All {
		for _, c := range ctx.Reg.Concepts {
			if c.Draft {
				ids = append(ids, c.ID)
			}
		}
	} else {
		touched := map[string]bool{}
		for _, fc := range ctx.Changes.Files {
			if fc.Path == registry.Path {
				for id := range drafts {
					touched[id] = true
				}
				continue
			}
			if c := ctx.Reg.Owner(fc.Path); c != nil && drafts[c.ID] {
				touched[c.ID] = true
			}
		}
		for _, c := range ctx.Reg.Concepts {
			if touched[c.ID] {
				ids = append(ids, c.ID)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return []Finding{{
		Severity: Warning,
		Entry:    "concepts",
		Message: "draft concepts: " + strings.Join(ids, ", ") +
			". Finish each with 'arc concept promote <id> --summary ... --reason ...'.",
	}}, nil
}
