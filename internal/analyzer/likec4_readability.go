package analyzer

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

func init() { MustRegister(likeC4ReadabilityAnalyzer{}) }

type likeC4ReadabilityAnalyzer struct{}

func (likeC4ReadabilityAnalyzer) Meta() Meta {
	return Meta{
		ID:    "likec4-readability",
		Title: "LikeC4 ARCH-READABILITY Invariants",

		Summary: "Keeps each architecture diagram small enough to read.",

		Codes:       []string{"ARCH-READABILITY"},
		Scope:       "file",
		DefaultMode: ModeBlock,
		DefaultThresholds: map[string]float64{
			"max_nodes":   10,
			"max_edges":   16,
			"max_density": 1.8,
			"max_degree":  6,
		},
	}
}

var (
	c4CompDeclRe   = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:component|container|module|store)\b`)
	c4RelRe        = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_.]*)\s*(?:-\[[^\]]*\])?->\s*([A-Za-z_][A-Za-z0-9_.]*)`)
	c4ViewStartRe  = regexp.MustCompile(`(?m)^\s*view\s+([A-Za-z_][A-Za-z0-9_]*)`)
	c4AutoLayoutRe = regexp.MustCompile(`\bautoLayout\b`)
	c4DescRe       = regexp.MustCompile(`\bdescription\s+['"][^'"]+['"]`)
	c4IncludeRe    = regexp.MustCompile(`(?m)^\s*include\s+(.+)$`)
)

func (likeC4ReadabilityAnalyzer) Run(in Input) ([]Finding, error) {
	maxNodes := int(in.Threshold("max_nodes", 10))
	maxEdges := int(in.Threshold("max_edges", 16))
	maxDensity := in.Threshold("max_density", 1.8)
	maxDegree := int(in.Threshold("max_degree", 6))

	var c4Files []string
	for _, f := range in.Files {
		if strings.EqualFold(filepath.Ext(f), ".c4") {
			c4Files = append(c4Files, f)
		}
	}
	if len(c4Files) == 0 {
		return nil, nil
	}

	var out []Finding
	for _, f := range c4Files {
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		src := string(data)

		// Parse all model nodes and directed edges once per file.
		allNodes := map[string]bool{}
		for _, m := range c4CompDeclRe.FindAllStringSubmatch(src, -1) {
			allNodes[m[1]] = true
		}
		type edgePair struct{ from, to string }
		var allEdges []edgePair
		for _, m := range c4RelRe.FindAllStringSubmatch(src, -1) {
			allEdges = append(allEdges, edgePair{from: lastSeg(m[1]), to: lastSeg(m[2])})
		}

		views := extractViewBlocks(src)
		if len(views) == 0 {
			views = []viewBlock{{name: "default", body: "include *\n"}}
		}

		// Evaluate all 5 invariants per view (canvases rendered to humans).
		for _, vb := range views {
			if vb.name != "default" && (!c4DescRe.MatchString(vb.body) || !c4AutoLayoutRe.MatchString(vb.body)) {
				out = append(out, Finding{
					Code:    "ARCH-READABILITY:R-LAYOUT",
					Path:    f,
					Message: fmt.Sprintf("R-LAYOUT: view %q must declare both a non-empty description and explicit autoLayout", vb.name),
				})
			}
			hasTopWildcard := false
			hasNestedWildcard := false
			hasAnyWildcard := false
			included := map[string]bool{}
			for _, m := range c4IncludeRe.FindAllStringSubmatch(vb.body, -1) {
				rawInc := strings.TrimSpace(m[1])
				for _, part := range strings.Split(rawInc, ",") {
					inc := strings.TrimSpace(part)
					if inc == "" {
						continue
					}
					if inc == "*" {
						hasTopWildcard = true
					}
					if strings.Count(inc, ".") >= 2 && strings.Contains(inc, "*") {
						hasNestedWildcard = true
					}
					if strings.Contains(inc, "*") || strings.Contains(inc, "->") {
						hasAnyWildcard = true
					} else {
						included[lastSeg(inc)] = true
					}
				}
			}
			if hasTopWildcard && hasNestedWildcard {
				out = append(out, Finding{
					Code:    "ARCH-READABILITY:R-LEVELS",
					Path:    f,
					Message: fmt.Sprintf("R-LEVELS: view %q mixes top-level (*) and nested component (*.*) wildcards on one canvas", vb.name),
				})
			}

			viewNodes := included
			if hasAnyWildcard || len(viewNodes) == 0 {
				viewNodes = allNodes
			}
			nodeCount := len(viewNodes)
			deg := map[string]int{}
			edgeCount := 0
			for _, e := range allEdges {
				if viewNodes[e.from] && viewNodes[e.to] {
					edgeCount++
					deg[e.from]++
					deg[e.to]++
				}
			}

			// 1. R-NODES <= 10
			if nodeCount > maxNodes {
				out = append(out, Finding{
					Code:    "ARCH-READABILITY:R-NODES",
					Path:    f,
					Metric:  float64(nodeCount),
					Message: fmt.Sprintf("R-NODES: view %q has %d nodes (exceeds readable cap of %d); split into nested container/component sub-views", vb.name, nodeCount, maxNodes),
				})
			}

			// 2. R-EDGES <= 16 and density <= 1.8
			if edgeCount > maxEdges {
				out = append(out, Finding{
					Code:    "ARCH-READABILITY:R-EDGES",
					Path:    f,
					Metric:  float64(edgeCount),
					Message: fmt.Sprintf("R-EDGES: view %q has %d edges (exceeds cap of %d); group or decompose view", vb.name, edgeCount, maxEdges),
				})
			} else if nodeCount > 0 && float64(edgeCount)/float64(nodeCount) > maxDensity {
				out = append(out, Finding{
					Code:    "ARCH-READABILITY:R-EDGES",
					Path:    f,
					Metric:  float64(edgeCount) / float64(nodeCount),
					Message: fmt.Sprintf("R-EDGES: view %q edge/node density %.2f exceeds cap of %.1f", vb.name, float64(edgeCount)/float64(nodeCount), maxDensity),
				})
			}

			// 3. R-HUB max_degree <= 6
			for n, d := range deg {
				if d > maxDegree {
					out = append(out, Finding{
						Code:      "ARCH-READABILITY:R-HUB",
						Path:      f,
						Component: n,
						Metric:    float64(d),
						Message:   fmt.Sprintf("R-HUB: view %q node %q has degree %d (> cap %d); reduce hub fan-in/out or split view", vb.name, n, d, maxDegree),
					})
				}
			}
		}
	}
	return out, nil
}

type viewBlock struct {
	name string
	body string
}

func extractViewBlocks(src string) []viewBlock {
	var out []viewBlock
	locs := c4ViewStartRe.FindAllStringSubmatchIndex(src, -1)
	for _, loc := range locs {
		name := src[loc[2]:loc[3]]
		open := strings.IndexByte(src[loc[1]:], '{')
		if open < 0 {
			continue
		}
		start := loc[1] + open
		depth := 0
		end := start
		for i := start; i < len(src); i++ {
			if src[i] == '{' {
				depth++
			} else if src[i] == '}' {
				depth--
				if depth == 0 {
					end = i
					break
				}
			}
		}
		if end > start {
			out = append(out, viewBlock{name: name, body: src[start+1 : end]})
		}
	}
	return out
}

func lastSeg(s string) string {
	if i := strings.LastIndex(s, "."); i >= 0 {
		return s[i+1:]
	}
	return s
}
