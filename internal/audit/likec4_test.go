package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func TestRenderLikeC4_StandaloneGrammarNestedViewsAndConfig(t *testing.T) {
	reg := &registry.Registry{
		Version: 1,
		System:  registry.System{Name: "sundering", Summary: "Tactical roguelite"},
	}
	g := &GraphReport{
		System: "sundering",
		Nodes: []GraphNode{
			{ID: "combat", Name: "Combat", Summary: "Combat loop", FileCount: 15, SymbolCount: 60},
			{ID: "core", Name: "Core", Summary: "Shared types", FileCount: 4, SymbolCount: 12},
		},
		Edges: []GraphEdge{
			{From: "combat", To: "core", Count: 7},
		},
	}

	c4 := RenderLikeC4(reg, g)
	for _, want := range []string{
		"element system",
		"element container",
		"element component",
		"element store",
		"relationship uses",
		"sundering.combat -[uses]-> sundering.core",
		"autoLayout TopBottom",
		"view sundering_combat of sundering.combat",
		"autoLayout LeftRight",
	} {
		if !strings.Contains(c4, want) {
			t.Errorf("RenderLikeC4 missing %q in:\n%s", want, c4)
		}
	}

	dir := t.TempDir()
	outPath := filepath.Join(dir, "architecture", "sundering.c4")
	if err := WriteLikeC4(outPath, c4); err != nil {
		t.Fatalf("WriteLikeC4: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "architecture", "likec4.config.json")); err != nil {
		t.Errorf("expected likec4.config.json next to .c4: %v", err)
	}
	raw, _ := os.ReadFile(outPath)
	if ExtractGeneratedLikeC4(string(raw)) != c4 {
		t.Errorf("ExtractGeneratedLikeC4 did not round-trip")
	}
}
