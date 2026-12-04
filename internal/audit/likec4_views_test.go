package audit

import (
	"reflect"
	"testing"
)

// agoraShape mirrors the Agora graph from arc-xdl: nine components, a hub
// (server) with degree 7, and identicon whose only caller is web.
func agoraShape() ([]GraphNode, []GraphEdge) {
	var nodes []GraphNode
	for _, id := range []string{"store", "posting", "httpx", "api", "web", "mcp", "identicon", "server", "cli", "lonely"} {
		nodes = append(nodes, GraphNode{ID: id, Name: id})
	}
	pairs := [][2]string{
		{"api", "httpx"}, {"api", "posting"}, {"api", "store"},
		{"cli", "posting"}, {"cli", "server"}, {"cli", "store"},
		{"mcp", "httpx"}, {"mcp", "posting"}, {"mcp", "store"},
		{"posting", "store"},
		{"server", "api"}, {"server", "httpx"}, {"server", "mcp"}, {"server", "posting"}, {"server", "store"}, {"server", "web"},
		{"web", "httpx"}, {"web", "identicon"}, {"web", "store"},
	}
	var edges []GraphEdge
	for _, p := range pairs {
		edges = append(edges, GraphEdge{From: p[0], To: p[1], Count: 1})
	}
	return nodes, edges
}

// TestPartitionViewsKeepsNeighboursTogether guards arc-xdl: every component
// lands in exactly one core, no canvas holds a component without an edge on
// that canvas (except the part for components with no edges at all), and
// every canvas stays inside the readability limits.
func TestPartitionViewsKeepsNeighboursTogether(t *testing.T) {
	nodes, edges := agoraShape()
	parts := partitionViews(nodes, edges)
	g := newViewGraph(nodes, edges)

	seen := map[string]int{}
	for _, p := range parts {
		for _, id := range p.core {
			seen[id]++
		}
		ids := p.all()
		if !g.fits(ids) {
			t.Errorf("part %v exceeds the readability limits", ids)
		}
		if len(p.core) == 1 && p.core[0] == "lonely" {
			continue
		}
		in := map[string]bool{}
		for _, id := range ids {
			in[id] = true
		}
		for _, id := range ids {
			linked := false
			for _, e := range g.edges {
				if (e[0] == id && in[e[1]]) || (e[1] == id && in[e[0]]) {
					linked = true
				}
			}
			if !linked {
				t.Errorf("part %v: %s has no edge on its canvas", ids, id)
			}
		}
	}
	for _, n := range nodes {
		if seen[n.ID] != 1 {
			t.Errorf("%s is in %d cores, want 1", n.ID, seen[n.ID])
		}
	}
	if last := parts[len(parts)-1]; !reflect.DeepEqual(last.core, []string{"lonely"}) {
		t.Errorf("components without edges should share the last part, got %v", last.core)
	}
	if again := partitionViews(nodes, edges); !reflect.DeepEqual(again, parts) {
		t.Errorf("partition is not deterministic:\n%v\n%v", parts, again)
	}
}
