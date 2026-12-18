package gate

import (
	"strings"

	"github.com/Yalton/arc/internal/brief"
)

// checkPlacement fails every added file brief.Place reports unowned: not a
// module, ignored, owned or tool configuration. Only the change set is
// judged, so pre-existing unowned files pass.
func checkPlacement(ctx *Context) ([]Finding, error) {
	var out []Finding
	for _, path := range ctx.Changes.Added() {
		res := brief.Place(ctx.Reg, path)
		if res.Status != brief.StatusUnowned {
			continue
		}
		out = append(out, Finding{
			Path:    path,
			Entry:   "concepts",
			Message: strings.TrimPrefix(brief.PlaceMessage(res), path+": "),
		})
	}
	return out, nil
}
