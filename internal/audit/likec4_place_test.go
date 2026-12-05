package audit

import (
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func placeGraph() *GraphReport {
	return &GraphReport{
		System: "sundering",
		Nodes: []GraphNode{
			{ID: "combat", Name: "Combat", Summary: "Combat loop", FileCount: 15, SymbolCount: 60},
			{ID: "core", Name: "Core", Summary: "Shared types", FileCount: 4, SymbolCount: 12},
		},
		Edges: []GraphEdge{{From: "combat", To: "core", Count: 7}},
	}
}

// A registry that sets system.likec4 renders `extend <node>` with the
// system as a container, every reference qualified by the node, and a
// deployment block with a deployment view (arc-3ky).
func TestRenderLikeC4ExtendsAndDeployment(t *testing.T) {
	reg := &registry.Registry{Version: 1, System: registry.System{
		Name: "sundering", Summary: "Tactical roguelite",
		LikeC4: &registry.LikeC4{
			Extends: "games.chainShot",
			Deployment: []registry.DeploymentEnv{{
				ID: "desktop", Title: "Player desktop",
				Nodes: []registry.DeploymentNode{{ID: "player_pc", Title: "Player machine", Description: "Host or client"}},
			}},
		},
	}}
	got := RenderLikeC4(reg, placeGraph())
	golden(t, "likec4_extends_deployment.c4", got)
	dir := t.TempDir()
	if err := EnsureLikeC4Spec(dir); err != nil {
		t.Fatal(err)
	}
	checkBaseGrammar(t, got, dir)
}

// Without system.likec4, or with it empty, the output is unchanged, so
// enrolled repositories' maps do not go stale.
func TestRenderLikeC4EmptyPlacementUnchanged(t *testing.T) {
	plain := RenderLikeC4(&registry.Registry{Version: 1, System: registry.System{Name: "sundering"}}, placeGraph())
	empty := RenderLikeC4(&registry.Registry{Version: 1, System: registry.System{Name: "sundering", LikeC4: &registry.LikeC4{}}}, placeGraph())
	if plain != empty {
		t.Fatalf("empty system.likec4 changed the output:\n%s\nvs\n%s", plain, empty)
	}
}
