package analyzer

import (
	"fmt"
	"sort"
	"strings"
)

func init() { MustRegister(cyclesAnalyzer{}) }

type cyclesAnalyzer struct{}

func (cyclesAnalyzer) Meta() Meta {
	return Meta{
		ID:    "cycles",
		Title: "Component Dependency Cycles",

		Summary:      "Finds components that import each other in a loop.",
		Scope:        "component",
		DefaultMode:  ModeBlock,
		BaseCompared: true,
	}
}

func (cyclesAnalyzer) Run(in Input) ([]Finding, error) {
	g, err := buildComponentGraph(in)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(g.Concepts))
	for i, c := range g.Concepts {
		ids[i] = c.ID
	}
	var out []Finding
	for _, scc := range TarjanSCC(ids, g.Adj) {
		if len(scc) >= 2 {
			sort.Strings(scc)
			out = append(out, Finding{
				Code:      "AUDIT-CYCLES",
				Component: scc[0],
				Path:      scc[0],
				Metric:    float64(len(scc)),
				Members:   scc,
				Message:   fmt.Sprintf("component dependency cycle involving: %s", strings.Join(scc, " <-> ")),
			})
		}
	}
	return out, nil
}
