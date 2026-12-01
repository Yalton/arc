package analyzer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func TestAll12BuiltInAnalyzersRegistered(t *testing.T) {
	want := []string{
		"cycles", "layers", "god-hubs", "dead-code",
		"outside-adapters", "data-ownership", "scattered-config",
		"undocumented-interfaces", "untested-components", "unused-packages",
		"hotspots", "clones", "spec-drift",
	}
	for _, id := range want {
		if Default.Get(id) == nil {
			t.Errorf("built-in analyzer %q not registered in Default", id)
		}
	}
}

func TestAnalyzers_EndToEndFlawDetection(t *testing.T) {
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

	// Build a synthetic Python repo exhibiting every architectural flaw:
	// - cycles + layers: alpha <-> beta
	// - god-hubs: core imported by 4 components
	// - dead-code: orphan has 0 edges
	// - outside-adapters: both alpha and beta import requests directly
	// - data-ownership: both alpha and beta execute INSERT INTO orders
	// - scattered-config: alpha reads os.environ directly
	// - undocumented-interfaces: alpha defines @app.get("/secret-admin") not in SPEC.md
	// - untested-components: orphan has 0 tests
	// - unused-packages: pyproject.toml declares "unused-pkg"
	// - clones: alpha and gamma share a 12-line identical block
	cloneBlock := `def compute_tax(amount):
    rate = 0.08
    subtotal = amount * rate
    fee = subtotal + 1.50
    rounded = round(fee, 2)
    adjusted = rounded * 1.01
    bonus = adjusted - 0.10
    capped = min(bonus, 999.0)
    floored = max(capped, 0.0)
    final_val = floored + amount
    audit_log = str(final_val)
    return final_val
`
	mustWrite("SPEC.md", "# Demo\nDocumented route: /healthz\n")
	mustWrite("pyproject.toml", "[project]\ndependencies = [\"requests>=2.0\", \"unused-pkg>=1.0\"]\n")
	mustWrite("src/core/core.py", "def shared():\n    return 1\n")
	mustWrite("src/core/test_core.py", "from src.core import core\n")
	mustWrite("src/alpha/a.py", "import os\nimport requests\nfrom src.beta import b\nfrom src.core import core\nKEY = os.environ['SECRET']\nSQL = 'INSERT INTO orders VALUES (1)'\n@app.get('/secret-admin')\ndef secret(): pass\n"+cloneBlock)
	mustWrite("src/beta/b.py", "import requests\nfrom src.alpha import a\nfrom src.core import core\nSQL = 'UPDATE orders SET x=1'\n")
	mustWrite("src/gamma/g.py", "from src.core import core\n"+cloneBlock)
	mustWrite("src/delta/d.py", "from src.core import core\n")
	mustWrite("src/orphan/o.py", "def lonely():\n    return 0\n")

	reg := &registry.Registry{
		Version: 1,
		System:  registry.System{Name: "demo"},
		Concepts: []registry.Concept{
			{ID: "core", Name: "Core", Summary: "Shared domain primitives and helpers", Paths: []string{"src/core/**"}},
			{ID: "alpha", Name: "Alpha", Summary: "Order billing checkout processor service", Paths: []string{"src/alpha/**"}},
			{ID: "beta", Name: "Beta", Summary: "Order billing checkout processor service", Paths: []string{"src/beta/**"}},
			{ID: "gamma", Name: "Gamma", Summary: "Analytics reporting aggregator", Paths: []string{"src/gamma/**"}},
			{ID: "delta", Name: "Delta", Summary: "Notification dispatcher", Paths: []string{"src/delta/**"}},
			{ID: "orphan", Name: "Orphan", Summary: "Legacy unused module", Paths: []string{"src/orphan/**"}},
		},
		Boundaries: []registry.Boundary{
			{ID: "no-a-to-b", From: []string{"alpha"}, Deny: []string{"beta"}, Reason: "Layer rule"},
		},
	}

	files := []string{
		"src/core/core.py", "src/core/test_core.py",
		"src/alpha/a.py", "src/beta/b.py", "src/gamma/g.py", "src/delta/d.py", "src/orphan/o.py",
	}

	findings, err := Default.RunAll(Input{Root: root, Reg: reg, Files: files}, nil, nil)
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	codes := map[string]bool{}
	for _, f := range findings {
		codes[f.Code] = true
	}

	wantCodes := []string{
		"AUDIT-CYCLES",
		"AUDIT-LAYERS",
		"AUDIT-HUBS",
		"AUDIT-DEAD",
		"AUDIT-OUTSIDE-ADAPTERS",
		"AUDIT-DATA-OWNERSHIP",
		"AUDIT-SCATTERED-CONFIG",
		"AUDIT-UNDOCUMENTED-INTERFACES",
		"AUDIT-UNTESTED-COMPONENTS",
		"AUDIT-UNUSED-PACKAGES",
		"AUDIT-CLONES",
		"AUDIT-SPEC-DRIFT",
	}
	for _, want := range wantCodes {
		if !codes[want] {
			t.Errorf("expected finding %s, got codes=%v (all: %+v)", want, codes, findings)
		}
	}
}
