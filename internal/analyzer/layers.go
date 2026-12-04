package analyzer

import (
	"fmt"
	"strings"
)

func init() { MustRegister(layersAnalyzer{}) }

type layersAnalyzer struct{}

func (layersAnalyzer) Meta() Meta {
	return Meta{
		ID:    "layers",
		Title: "Layer & Boundary Violations",

		Summary:      "Finds imports that cross a boundary the registry forbids.",
		Scope:        "component",
		DefaultMode:  ModeBlock,
		BaseCompared: true,
	}
}

func (layersAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil || len(in.Reg.Boundaries) == 0 {
		return nil, nil
	}
	g, err := buildComponentGraph(in)
	if err != nil {
		return nil, err
	}
	var out []Finding
	for _, e := range g.Edges {
		for _, b := range in.Reg.Boundaries {
			if sliceHas(b.From, e.From) && sliceHas(b.Deny, e.To) {
				out = append(out, Finding{
					Code:      "AUDIT-LAYERS",
					Component: e.From,
					Path:      e.From,
					Metric:    float64(e.Count),
					Message:   fmt.Sprintf("boundary %s violated: %s imports %s (%d refs): %s", b.ID, e.From, e.To, e.Count, strings.TrimSpace(b.Reason)),
				})
			}
		}
	}
	return out, nil
}

func sliceHas(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
