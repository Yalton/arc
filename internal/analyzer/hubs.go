package analyzer

import (
	"fmt"

	"github.com/Yalton/arc/internal/registry"
)

func init() { MustRegister(hubsAnalyzer{}) }

type hubsAnalyzer struct{}

func (hubsAnalyzer) Meta() Meta {
	return Meta{
		ID:    "god-hubs",
		Title: "God-Hub Components",

		Summary: "Finds components that too much of the code depends on, or that depend on too much.",

		Codes:        []string{"AUDIT-HUBS"},
		Scope:        "component",
		DefaultMode:  ModeBlock,
		BaseCompared: true,
		DefaultThresholds: map[string]float64{
			"hub_multiplier": 3.0,
			"min_components": 4,
		},
	}
}

// isEntry reports whether a concept is an entry point: kind entrypoint, a
// conventional entry id, or a script run directly (runDirectly). An entry point
// wires the rest together, so a high fan-out is its job; fan-in is still
// judged (arc-qvi).
func isEntry(in Input, g *compGraph, id, kind string, scripts map[string]bool) bool {
	return kind == registry.KindEntrypoint || isEntryPointConcept(id) || runDirectly(in, g.CompFiles[id], scripts)
}

// Run judges dependencies only: fan-in and fan-out against the median.
// Size is left to limits.file_lines and limits.function_lines, which name
// the file or function to change; a concept-wide size score flagged large
// concepts whatever their quality (arc-ol3).
func (hubsAnalyzer) Run(in Input) ([]Finding, error) {
	g, err := buildComponentGraph(in)
	if err != nil {
		return nil, err
	}
	minComps := int(in.Threshold("min_components", 4))
	if len(g.Concepts) < minComps {
		return nil, nil
	}
	mult := in.Threshold("hub_multiplier", 3.0)

	fanIns := make([]float64, len(g.Concepts))
	fanOuts := make([]float64, len(g.Concepts))
	for i, c := range g.Concepts {
		fanIns[i] = float64(g.FanIn[c.ID])
		fanOuts[i] = float64(g.FanOut[c.ID])
	}

	medIn := medianFloat(fanIns)
	medOut := medianFloat(fanOuts)

	inThresh := medIn * mult
	if inThresh < 3 {
		inThresh = 3
	}
	outThresh := medOut * mult
	if outThresh < 4 {
		outThresh = 4
	}

	var out []Finding
	var scripts map[string]bool // read only when a fan-out is over the threshold
	for i, c := range g.Concepts {
		if fanOuts[i] > outThresh && scripts == nil {
			scripts = packageScripts(in)
		}
		switch {
		case fanIns[i] > inThresh && !c.IsHub():
			out = append(out, Finding{
				Code:      "AUDIT-HUBS",
				Component: c.ID,
				Path:      c.ID,
				Metric:    fanIns[i],
				Message:   fmt.Sprintf("god-hub %q has fan-in %.0f (>%.1fx median %.1f); split or extract narrow interfaces", c.ID, fanIns[i], mult, medIn),
			})
		case fanOuts[i] > outThresh && !isEntry(in, g, c.ID, c.Kind, scripts):
			out = append(out, Finding{
				Code:      "AUDIT-HUBS",
				Component: c.ID,
				Path:      c.ID,
				Metric:    fanOuts[i],
				Message:   fmt.Sprintf("god-hub %q has fan-out %.0f (>%.1fx median %.1f); decouple responsibilities", c.ID, fanOuts[i], mult, medOut),
			})
		}
	}
	return out, nil
}
