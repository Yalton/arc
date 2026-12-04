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
	if err := WriteLikeC4(outPath, c4, ""); err != nil {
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

// TestLikeC4ConfigNamedAfterSystem guards arc-4d6: in a linked worktree the
// folder above architecture/ is the worktree's name, not the project's.
func TestLikeC4ConfigNamedAfterSystem(t *testing.T) {
	for _, c := range []struct{ system, want string }{
		{"Agora", "agora"},
		{"my proj", "my-proj"},
		{"", "slices-1-3"},
	} {
		dir := filepath.Join(t.TempDir(), ".worktrees", "slices-1-3", "architecture")
		if err := WriteLikeC4(filepath.Join(dir, "x.c4"), "// arc:likec4:begin\n// arc:likec4:end\n", c.system); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "likec4.config.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"name": "`+c.want+`"`) {
			t.Errorf("system %q: config %s, want name %q", c.system, raw, c.want)
		}
	}
}
