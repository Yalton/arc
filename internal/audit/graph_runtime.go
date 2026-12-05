package audit

import (
	"sort"

	"github.com/Yalton/arc/internal/registry"
)

// RuntimeEdge is a declared runtime link between two concepts
// (concepts[].talks_to), such as HTTP, D-Bus or cron. Imports do not show it.
type RuntimeEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Via  string `json:"via"`
}

// runtimeEdges lists every talks_to entry of reg whose ends both exist, in
// registry order. The result is nil when no concept declares one.
func runtimeEdges(reg *registry.Registry) []RuntimeEdge {
	var out []RuntimeEdge
	for _, c := range reg.Concepts {
		for _, t := range c.TalksTo {
			if reg.Concept(t.To) != nil && t.To != c.ID {
				out = append(out, RuntimeEdge{From: c.ID, To: t.To, Via: t.Via})
			}
		}
	}
	return out
}

// exemptFromDead reports whether AUDIT-DEAD must not judge a concept: it is
// an entry concept (by kind or by its conventional id), or it has a declared
// runtime link at either end.
func exemptFromDead(reg *registry.Registry, id string, runtime map[string]bool) bool {
	if runtime[id] || isEntryConcept(id) {
		return true
	}
	c := reg.Concept(id)
	return c != nil && c.Kind != ""
}

// withRuntimeForViews returns the import edges plus one edge per runtime link
// whose ordered pair has no import edge, so view grouping and readability
// limits see every relation the map draws. Without runtime links it returns
// edges itself.
func withRuntimeForViews(edges []GraphEdge, rt []RuntimeEdge) []GraphEdge {
	if len(rt) == 0 {
		return edges
	}
	have := map[[2]string]bool{}
	for _, e := range edges {
		have[[2]string{e.From, e.To}] = true
	}
	out := append([]GraphEdge{}, edges...)
	for _, e := range rt {
		k := [2]string{e.From, e.To}
		if !have[k] {
			have[k] = true
			out = append(out, GraphEdge{From: e.From, To: e.To, Count: 1})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		return out[i].To < out[j].To
	})
	return out
}
