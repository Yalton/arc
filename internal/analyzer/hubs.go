package analyzer

import (
	"bytes"
	"fmt"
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
	weights := make([]float64, len(g.Concepts))
	for i, c := range g.Concepts {
		fanIns[i] = float64(g.FanIn[c.ID])
		fanOuts[i] = float64(g.FanOut[c.ID])
		lines, cc := 0, 0
		for _, f := range g.CompFiles[c.ID] {
			if data, ok := readFile(in, f); ok {
				lines += bytes.Count(data, []byte{'\n'}) + 1
				cc += estimateComplexity(string(data))
			}
		}
		weights[i] = float64(lines * cc)
	}

	medIn := medianFloat(fanIns)
	medOut := medianFloat(fanOuts)
	medW := medianFloat(weights)

	inThresh := medIn * mult
	if inThresh < 3 {
		inThresh = 3
	}
	outThresh := medOut * mult
	if outThresh < 4 {
		outThresh = 4
	}

	var out []Finding
	for i, c := range g.Concepts {
		switch {
		case fanIns[i] > inThresh:
			out = append(out, Finding{
				Code:      "AUDIT-HUBS",
				Component: c.ID,
				Path:      c.ID,
				Metric:    fanIns[i],
				Message:   fmt.Sprintf("god-hub %q has fan-in %.0f (>%.1fx median %.1f); split or extract narrow interfaces", c.ID, fanIns[i], mult, medIn),
			})
		case fanOuts[i] > outThresh:
			out = append(out, Finding{
				Code:      "AUDIT-HUBS",
				Component: c.ID,
				Path:      c.ID,
				Metric:    fanOuts[i],
				Message:   fmt.Sprintf("god-hub %q has fan-out %.0f (>%.1fx median %.1f); decouple responsibilities", c.ID, fanOuts[i], mult, medOut),
			})
		case medW > 0 && weights[i] > medW*mult*2 && weights[i] > 50000:
			out = append(out, Finding{
				Code:      "AUDIT-HUBS",
				Component: c.ID,
				Path:      c.ID,
				Metric:    weights[i],
				Message:   fmt.Sprintf("god-hub %q has size*complexity %.0f (>%.1fx median); split large files", c.ID, weights[i], mult),
			})
		}
	}
	return out, nil
}
