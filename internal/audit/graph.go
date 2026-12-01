package audit

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Yalton/arc/internal/imports"
	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/symbols"
)

// GraphNode represents one registry concept in the component dependency graph.
type GraphNode struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Summary     string   `json:"summary,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	FileCount   int      `json:"file_count"`
	SymbolCount int      `json:"symbol_count"`
	FanIn       int      `json:"fan_in"`
	FanOut      int      `json:"fan_out"`
}

// GraphEdge represents a directed import dependency between two concepts.
type GraphEdge struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Count   int      `json:"count"`
	Samples []string `json:"samples,omitempty"`
}

// GraphFinding is one deterministic graph audit finding.
type GraphFinding struct {
	Code     string `json:"code"` // AUDIT-CYCLES, AUDIT-LAYERS, AUDIT-HUBS, AUDIT-DEAD
	Severity string `json:"severity"`
	Path     string `json:"path,omitempty"`
	Message  string `json:"message"`
}

// GraphReport is the deterministic L4 architecture graph + audit summary.
type GraphReport struct {
	System      string         `json:"system"`
	Nodes       []GraphNode    `json:"nodes"`
	Edges       []GraphEdge    `json:"edges"`
	Findings    []GraphFinding `json:"findings"`
	HealthScore int            `json:"health_score"`
}

// BuildGraph extracts the concept-level dependency graph from reg, imports,
// and exported symbols, and runs deterministic graph audits (cycles, layer
// violations, >3x median god-hubs, and isolated/dead modules) with 0 LLM calls.
func BuildGraph(root string, reg *registry.Registry, files []string) (*GraphReport, error) {
	nodeIdx := make(map[string]int, len(reg.Concepts))
	nodes := make([]GraphNode, len(reg.Concepts))
	for i, c := range reg.Concepts {
		nodeIdx[c.ID] = i
		nodes[i] = GraphNode{
			ID:      c.ID,
			Name:    c.Name,
			Summary: strings.TrimSpace(c.Summary),
			Paths:   c.Paths,
		}
	}

	var ownedFiles []string
	fileConcept := map[string]string{}
	for _, f := range files {
		if reg.IsIgnored(f) {
			continue
		}
		if c := reg.Owner(f); c != nil {
			ownedFiles = append(ownedFiles, f)
			fileConcept[f] = c.ID
			nodes[nodeIdx[c.ID]].FileCount++
		}
	}

	provides, err := symbols.ByConcept(reg, root, ownedFiles, nil)
	if err != nil {
		return nil, err
	}
	for id, syms := range provides {
		if idx, ok := nodeIdx[id]; ok {
			nodes[idx].SymbolCount = len(syms)
		}
	}

	impsByFile, err := imports.Imports(root, ownedFiles)
	if err != nil {
		return nil, err
	}

	type edgeKey struct{ from, to string }
	edgeMap := map[edgeKey]*GraphEdge{}
	for _, f := range ownedFiles {
		srcID := fileConcept[f]
		for _, imp := range impsByFile[f] {
			if imp.Path == "" {
				continue
			}
			dst := resolveConceptForImport(reg, imp.Path)
			if dst == "" || dst == srcID {
				continue
			}
			k := edgeKey{srcID, dst}
			e, ok := edgeMap[k]
			if !ok {
				e = &GraphEdge{From: srcID, To: dst}
				edgeMap[k] = e
			}
			e.Count++
			if len(e.Samples) < 3 {
				e.Samples = append(e.Samples, fmt.Sprintf("%s:%d -> %s", f, imp.Line, imp.Path))
			}
		}
	}

	edges := make([]GraphEdge, 0, len(edgeMap))
	for _, e := range edgeMap {
		edges = append(edges, *e)
		nodes[nodeIdx[e.From]].FanOut++
		nodes[nodeIdx[e.To]].FanIn++
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].From != edges[j].From {
			return edges[i].From < edges[j].From
		}
		return edges[i].To < edges[j].To
	})

	findings := runGraphAudits(reg, nodes, edges)
	score := computeHealthScore(findings)

	return &GraphReport{
		System:      reg.System.Name,
		Nodes:       nodes,
		Edges:       edges,
		Findings:    findings,
		HealthScore: score,
	}, nil
}

func resolveConceptForImport(reg *registry.Registry, impPath string) string {
	if c := reg.Owner(impPath); c != nil {
		return c.ID
	}
	// Package/directory imports (e.g. "internal/gate" or "src/Core") may match
	// a concept's glob when probed with a synthetic file inside the directory.
	if c := reg.Owner(strings.TrimRight(impPath, "/") + "/_"); c != nil {
		return c.ID
	}
	return ""
}

func runGraphAudits(reg *registry.Registry, nodes []GraphNode, edges []GraphEdge) []GraphFinding {
	findings := []GraphFinding{}

	// 1. AUDIT-CYCLES: find strongly connected components with >=2 nodes (or self-loop).
	adj := map[string][]string{}
	for _, e := range edges {
		adj[e.From] = append(adj[e.From], e.To)
	}
	for _, scc := range tarjanSCC(nodes, adj) {
		if len(scc) >= 2 {
			sort.Strings(scc)
			findings = append(findings, GraphFinding{
				Code:     "AUDIT-CYCLES",
				Severity: "error",
				Path:     scc[0],
				Message:  fmt.Sprintf("component dependency cycle involving: %s", strings.Join(scc, " <-> ")),
			})
		}
	}

	// 2. AUDIT-LAYERS: edges violating registry boundaries (From -> Deny).
	for _, e := range edges {
		for _, b := range reg.Boundaries {
			if containsStr(b.From, e.From) && containsStr(b.Deny, e.To) {
				findings = append(findings, GraphFinding{
					Code:     "AUDIT-LAYERS",
					Severity: "error",
					Path:     e.From,
					Message:  fmt.Sprintf("boundary %s violated: %s imports %s (%d refs): %s", b.ID, e.From, e.To, e.Count, strings.TrimSpace(b.Reason)),
				})
			}
		}
	}

	// 3. AUDIT-HUBS: concepts with fan-in > 3x median (and fan-in >= 3).
	if len(nodes) >= 3 {
		fanIns := make([]int, len(nodes))
		for i, n := range nodes {
			fanIns[i] = n.FanIn
		}
		sort.Ints(fanIns)
		median := fanIns[len(fanIns)/2]
		threshold := median * 3
		if threshold < 3 {
			threshold = 3
		}
		for _, n := range nodes {
			if n.FanIn > threshold {
				findings = append(findings, GraphFinding{
					Code:     "AUDIT-HUBS",
					Severity: "warning",
					Path:     n.ID,
					Message:  fmt.Sprintf("god-hub %q has fan-in %d (>3x median %d); consider splitting or extracting narrow interfaces", n.ID, n.FanIn, median),
				})
			}
		}
	}

	// 4. AUDIT-DEAD: concepts with code files that have 0 incoming and 0 outgoing
	// concept edges (excluding common entry-point concept ids).
	if len(nodes) >= 2 {
		for _, n := range nodes {
			if n.FileCount == 0 || n.FanIn > 0 || n.FanOut > 0 || isEntryConcept(n.ID) {
				continue
			}
			findings = append(findings, GraphFinding{
				Code:     "AUDIT-DEAD",
				Severity: "warning",
				Path:     n.ID,
				Message:  fmt.Sprintf("isolated/dead module %q (%d files) has 0 incoming and 0 outgoing concept imports", n.ID, n.FileCount),
			})
		}
	}

	return findings
}

func isEntryConcept(id string) bool {
	switch strings.ToLower(id) {
	case "cli", "cmd", "main", "app", "entry", "entrypoint", "bin":
		return true
	}
	return false
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func computeHealthScore(findings []GraphFinding) int {
	score := 100
	for _, f := range findings {
		switch f.Severity {
		case "error":
			score -= 15
		case "warning":
			score -= 5
		}
	}
	if score < 0 {
		return 0
	}
	return score
}

func tarjanSCC(nodes []GraphNode, adj map[string][]string) [][]string {
	var (
		index   = 0
		indices = map[string]int{}
		lowlink = map[string]int{}
		onStack = map[string]bool{}
		stack   []string
		sccs    [][]string
	)
	var strongConnect func(v string)
	strongConnect = func(v string) {
		index++
		indices[v] = index
		lowlink[v] = index
		stack = append(stack, v)
		onStack[v] = true

		for _, w := range adj[v] {
			if indices[w] == 0 {
				strongConnect(w)
				if lowlink[w] < lowlink[v] {
					lowlink[v] = lowlink[w]
				}
			} else if onStack[w] {
				if indices[w] < lowlink[v] {
					lowlink[v] = indices[w]
				}
			}
		}

		if lowlink[v] == indices[v] {
			var scc []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				scc = append(scc, w)
				if w == v {
					break
				}
			}
			sccs = append(sccs, scc)
		}
	}
	for _, n := range nodes {
		if indices[n.ID] == 0 {
			strongConnect(n.ID)
		}
	}
	return sccs
}
