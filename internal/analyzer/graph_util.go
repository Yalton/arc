package analyzer

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/Yalton/arc/internal/imports"
	"github.com/Yalton/arc/internal/registry"
)

type compEdge struct {
	From    string
	To      string
	Count   int
	Samples []string
}

type compGraph struct {
	Concepts   []registry.Concept
	FileOwner  map[string]string
	OwnedFiles []string
	CompFiles  map[string][]string
	Imports    map[string][]imports.Import
	Edges      []compEdge
	Adj        map[string][]string
	FanIn      map[string]int
	FanOut     map[string]int
}

// graphMemo holds one component graph, built on first use. The graph
// depends only on Root, Reg, Files and ReadFile, which RunAll shares across
// analyzers, and analyzers treat it as read-only.
type graphMemo struct {
	once sync.Once
	g    *compGraph
	err  error
}

// buildComponentGraph returns the component graph for in, built once per
// RunAll: parsing every owned file's imports dominates analyzer cost in
// large repositories.
func buildComponentGraph(in Input) (*compGraph, error) {
	if in.graph == nil {
		return computeComponentGraph(in)
	}
	in.graph.once.Do(func() { in.graph.g, in.graph.err = computeComponentGraph(in) })
	return in.graph.g, in.graph.err
}

func computeComponentGraph(in Input) (*compGraph, error) {
	g := &compGraph{
		FileOwner: map[string]string{},
		CompFiles: map[string][]string{},
		Adj:       map[string][]string{},
		FanIn:     map[string]int{},
		FanOut:    map[string]int{},
	}
	if in.Reg == nil {
		return g, nil
	}
	g.Concepts = in.Reg.Concepts
	for _, f := range in.Files {
		if in.Reg.IsIgnored(f) || isTestFile(f) {
			continue
		}
		if c := in.Reg.Owner(f); c != nil {
			g.FileOwner[f] = c.ID
			g.OwnedFiles = append(g.OwnedFiles, f)
			g.CompFiles[c.ID] = append(g.CompFiles[c.ID], f)
		}
	}
	readFn := in.ReadFile
	if readFn == nil {
		readFn = defaultReadFile(in.Root)
	}
	imps, err := imports.ImportsWith(in.Root, g.OwnedFiles, imports.ReadFunc(readFn))
	if err != nil {
		return nil, err
	}
	g.Imports = imps

	type ek struct{ from, to string }
	edgeMap := map[ek]*compEdge{}
	for _, f := range g.OwnedFiles {
		src := g.FileOwner[f]
		for _, imp := range imps[f] {
			if imp.Path == "" {
				continue
			}
			dst := resolveConcept(in.Reg, imp.Path)
			if dst == "" || dst == src {
				continue
			}
			k := ek{src, dst}
			e, ok := edgeMap[k]
			if !ok {
				e = &compEdge{From: src, To: dst}
				edgeMap[k] = e
			}
			e.Count++
			if len(e.Samples) < 3 {
				e.Samples = append(e.Samples, f)
			}
		}
	}
	for _, e := range edgeMap {
		g.Edges = append(g.Edges, *e)
		g.Adj[e.From] = append(g.Adj[e.From], e.To)
		g.FanOut[e.From]++
		g.FanIn[e.To]++
	}
	sort.Slice(g.Edges, func(i, j int) bool {
		if g.Edges[i].From != g.Edges[j].From {
			return g.Edges[i].From < g.Edges[j].From
		}
		return g.Edges[i].To < g.Edges[j].To
	})
	return g, nil
}

func resolveConcept(reg *registry.Registry, impPath string) string {
	if c := reg.Owner(impPath); c != nil {
		return c.ID
	}
	if c := reg.Owner(strings.TrimRight(impPath, "/") + "/_"); c != nil {
		return c.ID
	}
	return ""
}

func defaultReadFile(root string) ReadFunc {
	return func(rel string) ([]byte, bool, error) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		fi, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		if err != nil || !fi.Mode().IsRegular() {
			return nil, false, err
		}
		data, err := os.ReadFile(p)
		return data, err == nil, err
	}
}

func readFile(in Input, rel string) ([]byte, bool) {
	fn := in.ReadFile
	if fn == nil {
		fn = defaultReadFile(in.Root)
	}
	data, ok, err := fn(rel)
	if err != nil || !ok {
		return nil, false
	}
	return data, true
}

func isTestFile(p string) bool {
	base := path.Base(p)
	lower := strings.ToLower(p)
	return registry.IsTest(p) ||
		strings.HasSuffix(base, "_test.go") ||
		strings.HasPrefix(base, "test_") ||
		strings.HasSuffix(base, "_test.py") ||
		strings.HasSuffix(base, "_test.gd") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.HasSuffix(base, "Test.cs") ||
		strings.HasSuffix(base, "Tests.cs") ||
		strings.Contains("/"+lower, "/tests/") ||
		strings.Contains("/"+lower, "/__tests__/") ||
		strings.Contains("/"+lower, "/testdata/")
}

func isCodeFile(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".cs", ".gd", ".rs", ".c", ".cpp", ".h", ".hpp", ".lua":
		return true
	}
	return false
}

func matchAnyGlob(globs []string, rel string) bool {
	rel = filepath.ToSlash(rel)
	for _, g := range globs {
		if ok, err := doublestar.PathMatch(g, rel); err == nil && ok {
			return true
		}
	}
	return false
}

// TarjanSCC returns the strongly connected components of nodes under adj.
func TarjanSCC(nodes []string, adj map[string][]string) [][]string {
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
			} else if onStack[w] && indices[w] < lowlink[v] {
				lowlink[v] = indices[w]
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
		if indices[n] == 0 {
			strongConnect(n)
		}
	}
	return sccs
}

func medianFloat(vals []float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	m := len(cp) / 2
	if len(cp)%2 == 1 {
		return cp[m]
	}
	return (cp[m-1] + cp[m]) / 2
}

func estimateComplexity(src string) int {
	// Lightweight branch-keyword count for deterministic O(n) complexity score.
	score := 1
	for _, tok := range []string{"if ", "elif ", "else if", "for ", "while ", "switch ", "case ", "catch ", "&&", "||"} {
		score += strings.Count(src, tok)
	}
	return score
}
