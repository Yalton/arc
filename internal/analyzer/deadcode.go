package analyzer

import (
	"fmt"
	"strings"
)

func init() { MustRegister(deadCodeAnalyzer{}) }

type deadCodeAnalyzer struct{}

func (deadCodeAnalyzer) Meta() Meta {
	return Meta{
		ID:    "dead-code",
		Title: "Dead / Unreferenced Components",

		Summary: "Finds components nothing imports and that import nothing.",

		Codes:        []string{"AUDIT-DEAD"},
		Scope:        "component",
		DefaultMode:  ModeBlock,
		BaseCompared: true,
	}
}

func (deadCodeAnalyzer) Run(in Input) ([]Finding, error) {
	g, err := buildComponentGraph(in)
	if err != nil {
		return nil, err
	}
	if len(g.Concepts) < 2 {
		return nil, nil
	}
	var out []Finding
	for _, c := range g.Concepts {
		if len(g.CompFiles[c.ID]) == 0 || g.FanIn[c.ID] > 0 || g.FanOut[c.ID] > 0 || isEntryPointConcept(c.ID) {
			continue
		}
		out = append(out, Finding{
			Code:      "AUDIT-DEAD",
			Component: c.ID,
			Path:      c.ID,
			Metric:    float64(len(g.CompFiles[c.ID])),
			Message:   fmt.Sprintf("unreferenced component %q (%d files) has 0 inbound and 0 outbound concept imports", c.ID, len(g.CompFiles[c.ID])),
		})
	}
	return out, nil
}

func isEntryPointConcept(id string) bool {
	switch strings.ToLower(id) {
	case "cli", "cmd", "main", "app", "entry", "entrypoint", "bin", "server", "api":
		return true
	}
	return false
}
