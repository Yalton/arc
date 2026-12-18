package gate

import (
	"fmt"
	"sort"
	"strings"
)

// reviewRank orders checks for a whole-tree review (gate --all, audit
// --gate): findings that point at real defects first, ownership
// bookkeeping last, so a repository being enrolled does not see its
// leaks, cycles and clones below a page of unowned files (arc-7ni).
var reviewRank = map[string]int{
	"leaks": 0, "boundaries": 1, "structure": 2, "analyzers": 3, "standards": 4,
	"rules": 5, "size": 6, "modules": 7, "likec4": 8, "flags": 9, "removals": 10,
	"registry": 11, "reasons": 12, "approval": 13, "baseline": 14, "tile": 15,
	"drafts": 16, "placement": 99,
}

// rankOf places external checks (checks.<id>) after the built-in defect
// checks and before the bookkeeping ones.
func rankOf(check string) int {
	if r, ok := reviewRank[check]; ok {
		return r
	}
	return 9
}

// ReviewOrder returns the findings stably sorted for a whole-tree review:
// by check (reviewRank), keeping each check's own order.
func ReviewOrder(fs []Finding) []Finding {
	out := append([]Finding(nil), fs...)
	sort.SliceStable(out, func(i, j int) bool { return rankOf(out[i].Check) < rankOf(out[j].Check) })
	return out
}

// CheckSummary counts findings per check in review order, e.g.
// "leaks 3, analyzers 2, placement 20"; "" when there are none.
func CheckSummary(fs []Finding) string {
	count := map[string]int{}
	var order []string
	for _, f := range ReviewOrder(fs) {
		if count[f.Check] == 0 {
			order = append(order, f.Check)
		}
		count[f.Check]++
	}
	parts := make([]string, len(order))
	for i, c := range order {
		parts[i] = fmt.Sprintf("%s %d", c, count[c])
	}
	return strings.Join(parts, ", ")
}
