package audit

import "sort"

// View readability limits, matching the likec4-readability analyzer's
// defaults (ARCH-READABILITY): nodes, edges, edge/node density, degree.
const (
	viewMaxNodes   = 10
	viewMaxEdges   = 16
	viewMaxDensity = 1.8
	viewMaxDegree  = 6
	viewCoreSize   = 6
	// Context neighbours stop at these softer caps so a canvas stays calm.
	contextMaxNodes = 7
	contextMaxEdges = 12
)

// viewPart is one generated canvas: core components it is about, plus
// context neighbours from other parts so the edges that cross between parts
// stay visible. A links part has no core: it draws edges no other canvas
// drew, with their two ends.
type viewPart struct {
	core    []string
	context []string
	links   bool
}

func (p viewPart) all() []string { return append(append([]string{}, p.core...), p.context...) }

// partitionViews splits a graph too large for one readable canvas into parts
// by connectivity rather than by order (arc-xdl):
//   - each part grows from the most connected component not yet placed,
//     through its strongest links, then takes in neighbours as context when
//     they draw edges no earlier canvas drew, inside the readability limits;
//   - a component already drawn as context with all its edges shown gets no
//     part of its own, so it never sits alone on a canvas;
//   - edges still undrawn at the end get links parts;
//   - components with no edges at all share their own parts.
//
// Every edge is drawn at least once, and the result is deterministic.
func partitionViews(nodes []GraphNode, edges []GraphEdge) []viewPart {
	g := newViewGraph(nodes, edges)
	assigned := map[string]bool{}
	drawn := map[string]bool{}    // components on some canvas
	shown := map[[2]string]bool{} // edges on some canvas
	var parts, isolated []viewPart
	var loners []string
	for _, id := range g.bySeedOrder() {
		if assigned[id] {
			continue
		}
		if len(g.adj[id]) == 0 {
			loners = append(loners, id)
			continue
		}
		if drawn[id] && g.allShown(id, shown) {
			continue
		}
		core := g.growCore(id, assigned)
		part := viewPart{core: core, context: g.contextFor(core, shown)}
		for _, n := range part.all() {
			drawn[n] = true
		}
		g.markShown(part.all(), shown)
		parts = append(parts, part)
	}
	parts = append(parts, g.linkParts(shown)...)
	for start := 0; start < len(loners); start += viewMaxNodes {
		end := min(start+viewMaxNodes, len(loners))
		isolated = append(isolated, viewPart{core: loners[start:end]})
	}
	return append(parts, isolated...)
}

// allShown reports whether every edge of id is already on some canvas.
func (g *viewGraph) allShown(id string, shown map[[2]string]bool) bool {
	for _, e := range g.edges {
		if (e[0] == id || e[1] == id) && !shown[e] {
			return false
		}
	}
	return true
}

// linkParts packs the edges no canvas drew into as few canvases as the
// context caps allow, in edge order.
func (g *viewGraph) linkParts(shown map[[2]string]bool) []viewPart {
	var parts []viewPart
	var cur []string
	in := map[string]bool{}
	flush := func() {
		if len(cur) > 0 {
			parts = append(parts, viewPart{context: cur, links: true})
			g.markShown(cur, shown)
		}
		cur, in = nil, map[string]bool{}
	}
	for _, e := range g.edges {
		if shown[e] {
			continue
		}
		next := append([]string{}, cur...)
		for _, n := range e {
			if !in[n] {
				next = append(next, n)
			}
		}
		if len(cur) > 0 && (len(next) > contextMaxNodes || g.edgeCount(next) > contextMaxEdges || !g.fits(next)) {
			flush()
			next = []string{e[0], e[1]}
		}
		cur = next
		for _, n := range cur {
			in[n] = true
		}
		shown[e] = true
	}
	flush()
	return parts
}

type viewGraph struct {
	ids    []string
	adj    map[string]map[string]int // undirected link weight (import count)
	edges  [][2]string               // directed edges, as the analyzer counts them
	degree map[string]int
}

func newViewGraph(nodes []GraphNode, edges []GraphEdge) *viewGraph {
	g := &viewGraph{adj: map[string]map[string]int{}, degree: map[string]int{}}
	known := map[string]bool{}
	for _, n := range nodes {
		g.ids = append(g.ids, n.ID)
		known[n.ID] = true
		g.adj[n.ID] = map[string]int{}
	}
	for _, e := range edges {
		if e.From == e.To || !known[e.From] || !known[e.To] {
			continue
		}
		w := max(e.Count, 1)
		g.adj[e.From][e.To] += w
		g.adj[e.To][e.From] += w
		g.edges = append(g.edges, [2]string{e.From, e.To})
		g.degree[e.From]++
		g.degree[e.To]++
	}
	return g
}

// bySeedOrder lists ids by descending degree, then id.
func (g *viewGraph) bySeedOrder() []string {
	out := append([]string{}, g.ids...)
	sort.SliceStable(out, func(i, j int) bool {
		if g.degree[out[i]] != g.degree[out[j]] {
			return g.degree[out[i]] > g.degree[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// growCore starts at seed and repeatedly adds the unassigned neighbour most
// strongly linked to the core, while the core fits the limits.
func (g *viewGraph) growCore(seed string, assigned map[string]bool) []string {
	core := []string{seed}
	in := map[string]bool{seed: true}
	assigned[seed] = true
	for len(core) < viewCoreSize {
		cands := g.neighbours(in, func(id string) bool { return !assigned[id] })
		added := false
		for _, c := range cands {
			if g.fits(append(append([]string{}, core...), c)) {
				core = append(core, c)
				in[c] = true
				assigned[c] = true
				added = true
				break
			}
		}
		if !added {
			break
		}
	}
	return core
}

// contextFor adds neighbours of core from anywhere in the graph, strongest
// links first. A neighbour joins only when it draws at least as many edges
// not yet shown on an earlier canvas as repeated ones, and the view stays
// under the context caps, so later canvases do not redraw the whole graph.
func (g *viewGraph) contextFor(core []string, shown map[[2]string]bool) []string {
	in := map[string]bool{}
	for _, id := range core {
		in[id] = true
	}
	view := append([]string{}, core...)
	var context []string
	for _, c := range g.neighbours(in, func(string) bool { return true }) {
		if len(view) >= contextMaxNodes {
			break
		}
		fresh, repeat := g.addedEdges(view, c, shown)
		next := append(append([]string{}, view...), c)
		if fresh == 0 || fresh < repeat || g.edgeCount(next) > contextMaxEdges || !g.fits(next) {
			continue
		}
		view = next
		context = append(context, c)
	}
	return context
}

// addedEdges counts the edges between c and view, split into those not yet
// shown and those already drawn elsewhere.
func (g *viewGraph) addedEdges(view []string, c string, shown map[[2]string]bool) (fresh, repeat int) {
	in := map[string]bool{}
	for _, id := range view {
		in[id] = true
	}
	for _, e := range g.edges {
		if (e[0] == c && in[e[1]]) || (e[1] == c && in[e[0]]) {
			if shown[e] {
				repeat++
			} else {
				fresh++
			}
		}
	}
	return fresh, repeat
}

func (g *viewGraph) markShown(ids []string, shown map[[2]string]bool) {
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	for _, e := range g.edges {
		if in[e[0]] && in[e[1]] {
			shown[e] = true
		}
	}
}

func (g *viewGraph) edgeCount(ids []string) int {
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	n := 0
	for _, e := range g.edges {
		if in[e[0]] && in[e[1]] {
			n++
		}
	}
	return n
}

// neighbours returns ids outside in that link to it and pass keep, sorted by
// total link weight to in (descending), then id.
func (g *viewGraph) neighbours(in map[string]bool, keep func(string) bool) []string {
	weight := map[string]int{}
	for id := range in {
		for n, w := range g.adj[id] {
			if !in[n] && keep(n) {
				weight[n] += w
			}
		}
	}
	out := make([]string, 0, len(weight))
	for n := range weight {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool {
		if weight[out[i]] != weight[out[j]] {
			return weight[out[i]] > weight[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// fits reports whether a view of these ids stays inside the readability limits.
func (g *viewGraph) fits(ids []string) bool {
	if len(ids) > viewMaxNodes {
		return false
	}
	in := map[string]bool{}
	for _, id := range ids {
		in[id] = true
	}
	deg := map[string]int{}
	count := 0
	for _, e := range g.edges {
		if in[e[0]] && in[e[1]] {
			count++
			deg[e[0]]++
			deg[e[1]]++
		}
	}
	if count > viewMaxEdges || float64(count)/float64(len(ids)) > viewMaxDensity {
		return false
	}
	for _, d := range deg {
		if d > viewMaxDegree {
			return false
		}
	}
	return true
}
