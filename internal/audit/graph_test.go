package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func TestBuildGraph_AuditsAndLikeC4(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Set up a repo with:
	// - cycle between alpha <-> beta
	// - boundary violation alpha -> beta
	// - hub "core" imported by 4 concepts (alpha, beta, gamma, delta) while median fan-in is 1 -> >3x median!
	// - isolated dead module "orphan"
	mustWrite("src/core/core.py", "def shared():\n    pass\n")
	mustWrite("src/alpha/a.py", "from src.beta import b\nfrom src.core import core\n")
	mustWrite("src/beta/b.py", "from src.alpha import a\nfrom src.core import core\n")
	mustWrite("src/gamma/g.py", "from src.core import core\n")
	mustWrite("src/delta/d.py", "from src.core import core\n")
	mustWrite("src/orphan/o.py", "def unused():\n    pass\n")

	reg := &registry.Registry{
		Version: 1,
		System:  registry.System{Name: "demo-app", Summary: "Demo system"},
		Concepts: []registry.Concept{
			{ID: "core", Name: "Core", Paths: []string{"src/core/**"}},
			{ID: "alpha", Name: "Alpha", Paths: []string{"src/alpha/**"}},
			{ID: "beta", Name: "Beta", Paths: []string{"src/beta/**"}},
			{ID: "gamma", Name: "Gamma", Paths: []string{"src/gamma/**"}},
			{ID: "delta", Name: "Delta", Paths: []string{"src/delta/**"}},
			{ID: "orphan", Name: "Orphan", Paths: []string{"src/orphan/**"}},
		},
		Boundaries: []registry.Boundary{
			{ID: "no-alpha-to-beta", From: []string{"alpha"}, Deny: []string{"beta"}, Reason: "Layer rule"},
		},
	}

	files := []string{
		"src/core/core.py",
		"src/alpha/a.py",
		"src/beta/b.py",
		"src/gamma/g.py",
		"src/delta/d.py",
		"src/orphan/o.py",
	}

	g, err := BuildGraph(root, reg, files)
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}

	codes := map[string]bool{}
	for _, f := range g.Findings {
		codes[f.Code] = true
	}
	for _, want := range []string{"AUDIT-CYCLES", "AUDIT-LAYERS", "AUDIT-HUBS", "AUDIT-DEAD"} {
		if !codes[want] {
			t.Errorf("missing finding %s (got: %+v)", want, g.Findings)
		}
	}
	if g.HealthScore >= 100 {
		t.Errorf("expected health score < 100, got %d", g.HealthScore)
	}

	c4 := RenderLikeC4(reg, g)
	if !strings.Contains(c4, "demo_app = system 'demo-app'") || !strings.Contains(c4, "demo_app.alpha -[uses]-> demo_app.core") {
		t.Fatalf("unexpected LikeC4 output:\n%s", c4)
	}

	// Verify WriteLikeC4 preserves manual notes outside markers.
	outPath := filepath.Join(root, "architecture", "demo-app.c4")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatal(err)
	}
	initial := "// Manual header\n" + likeC4Begin + "\nold\n" + likeC4End + "\n// Manual footer\n"
	if err := os.WriteFile(outPath, []byte(initial), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteLikeC4(outPath, c4, ""); err != nil {
		t.Fatalf("WriteLikeC4: %v", err)
	}
	written, _ := os.ReadFile(outPath)
	s := string(written)
	if !strings.Contains(s, "// Manual header") || !strings.Contains(s, "// Manual footer") || !strings.Contains(s, "demo_app.alpha -[uses]-> demo_app.core") {
		t.Errorf("WriteLikeC4 did not preserve manual sections:\n%s", s)
	}
}
