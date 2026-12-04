package analyzer

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

func init() { MustRegister(ownershipAnalyzer{}) }

type ownershipAnalyzer struct{}

func (ownershipAnalyzer) Meta() Meta {
	return Meta{
		ID:    "data-ownership",
		Title: "Shared Table / Data-Ownership Conflicts",

		Summary:     "Finds database tables written by more than one component.",
		Scope:       "component",
		DefaultMode: ModeBlock,
	}
}

var sqlWriteRe = regexp.MustCompile(`(?i)\b(?:INSERT\s+INTO|UPDATE|DELETE\s+FROM|CREATE\s+TABLE(?:\s+IF\s+NOT\s+EXISTS)?|ALTER\s+TABLE)\s+[` + "`" + `"\[]?([A-Za-z_][A-Za-z0-9_]*)[` + "`" + `"\]]?`)

func (ownershipAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil {
		return nil, nil
	}
	tableWriters := map[string]map[string]bool{}
	for _, f := range in.Files {
		if in.Reg.IsIgnored(f) || isTestFile(f) || !isCodeFile(f) {
			continue
		}
		c := in.Reg.Owner(f)
		if c == nil {
			continue
		}
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		for _, m := range sqlWriteRe.FindAllStringSubmatch(string(data), -1) {
			tbl := strings.ToLower(m[1])
			if tbl == "" || tbl == "set" || tbl == "values" {
				continue
			}
			if tableWriters[tbl] == nil {
				tableWriters[tbl] = map[string]bool{}
			}
			tableWriters[tbl][c.ID] = true
		}
	}

	var tables []string
	for t := range tableWriters {
		tables = append(tables, t)
	}
	sort.Strings(tables)

	var out []Finding
	for _, t := range tables {
		if len(tableWriters[t]) <= 1 {
			continue
		}
		comps := make([]string, 0, len(tableWriters[t]))
		for c := range tableWriters[t] {
			comps = append(comps, c)
		}
		sort.Strings(comps)
		out = append(out, Finding{
			Code:      "AUDIT-DATA-OWNERSHIP",
			Component: comps[0],
			Path:      comps[0],
			Metric:    float64(len(comps)),
			Message:   fmt.Sprintf("table %q is mutated by %d components (%s); assign single-component data ownership", t, len(comps), strings.Join(comps, ", ")),
		})
	}
	return out, nil
}
