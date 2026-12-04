package audit

import (
	"fmt"
	"reflect"
	"testing"
)

func graphOf(ids []string, pairs [][2]string) ([]GraphNode, []GraphEdge) {
	var nodes []GraphNode
	for _, id := range ids {
		nodes = append(nodes, GraphNode{ID: id, Name: id})
	}
	var edges []GraphEdge
	for _, p := range pairs {
		edges = append(edges, GraphEdge{From: p[0], To: p[1], Count: 1})
	}
	return nodes, edges
}

// agoraShape mirrors the Agora graph from arc-xdl: a hub (server) with
// degree 7, identicon whose only caller is web, and one unlinked component.
func agoraShape() ([]GraphNode, []GraphEdge) {
	return graphOf(
		[]string{"store", "posting", "httpx", "api", "web", "mcp", "identicon", "server", "cli", "lonely"},
		[][2]string{
			{"api", "httpx"}, {"api", "posting"}, {"api", "store"},
			{"cli", "posting"}, {"cli", "server"}, {"cli", "store"},
			{"mcp", "httpx"}, {"mcp", "posting"}, {"mcp", "store"},
			{"posting", "store"},
			{"server", "api"}, {"server", "httpx"}, {"server", "mcp"}, {"server", "posting"}, {"server", "store"}, {"server", "web"},
			{"web", "httpx"}, {"web", "identicon"}, {"web", "store"},
		})
}

// hubShape is one hub with more single-edge leaves than one canvas holds.
func hubShape() ([]GraphNode, []GraphEdge) {
	ids := []string{"hub"}
	var pairs [][2]string
	for i := 1; i <= 9; i++ {
		leaf := fmt.Sprintf("leaf%d", i)
		ids = append(ids, leaf)
		pairs = append(pairs, [2]string{leaf, "hub"})
	}
	return graphOf(ids, pairs)
}

// TestPartitionViews guards arc-xdl: every component and every edge is on
// some canvas, no canvas holds a component without an edge on that canvas
// (except the part for components with no edges at all), every canvas stays
// inside the readability limits, and the result is deterministic.
func TestPartitionViews(t *testing.T) {
	for name, shape := range map[string]func() ([]GraphNode, []GraphEdge){"agora": agoraShape, "hub": hubShape} {
		t.Run(name, func(t *testing.T) {
			nodes, edges := shape()
			parts := partitionViews(nodes, edges)
			g := newViewGraph(nodes, edges)
			drawnNodes, drawnEdges := map[string]bool{}, map[[2]string]bool{}
			for _, p := range parts {
				ids := p.all()
				if !g.fits(ids) {
					t.Errorf("part %v exceeds the readability limits", ids)
				}
				in := map[string]bool{}
				for _, id := range ids {
					in[id] = true
					drawnNodes[id] = true
				}
				linked := map[string]bool{}
				for _, e := range g.edges {
					if in[e[0]] && in[e[1]] {
						drawnEdges[e], linked[e[0]], linked[e[1]] = true, true, true
					}
				}
				if len(g.adj[ids[0]]) == 0 {
					continue // the part for components without edges
				}
				for _, id := range ids {
					if !linked[id] {
						t.Errorf("part %v: %s has no edge on its canvas", ids, id)
					}
				}
			}
			for _, n := range nodes {
				if !drawnNodes[n.ID] {
					t.Errorf("%s is on no canvas", n.ID)
				}
			}
			for _, e := range g.edges {
				if !drawnEdges[e] {
					t.Errorf("edge %v is on no canvas", e)
				}
			}
			if again := partitionViews(nodes, edges); !reflect.DeepEqual(again, parts) {
				t.Errorf("partition is not deterministic:\n%v\n%v", parts, again)
			}
		})
	}
}
