package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func TestBuiltInAnalyzersRegistered(t *testing.T) {
	want := []string{
		"cycles", "layers", "god-hubs", "dead-code",
		"data-ownership", "scattered-config",
		"untested-components", "unused-packages",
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
	// - data-ownership: both alpha and beta execute INSERT INTO orders
	// - scattered-config: alpha reads os.environ directly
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
	mustWrite("src/alpha/a.py", "import os\nimport requests\nfrom src.beta import b\nfrom src.core import core\nKEY = os.environ['SECRET']\nSQL = 'INSERT INTO orders VALUES (1)'\n"+cloneBlock)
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
		"AUDIT-DATA-OWNERSHIP",
		"AUDIT-SCATTERED-CONFIG",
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

// TestDeadCodeSkipsComponentsWithoutCode: the dead-code analyzer judges only
// components with source arc reads imports from.
func TestDeadCodeSkipsComponentsWithoutCode(t *testing.T) {
	root := t.TempDir()
	for p, c := range map[string]string{
		"src/a/a.py":      "from src.b import b\n",
		"src/b/b.py":      "X = 1\n",
		"src/orphan/o.py": "Y = 2\n",
		"assets/icon.png": "png",
	} {
		fp := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fp, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "d"}, Concepts: []registry.Concept{
		{ID: "a", Paths: []string{"src/a/**"}},
		{ID: "b", Paths: []string{"src/b/**"}},
		{ID: "orphan", Paths: []string{"src/orphan/**"}},
		{ID: "assets", Paths: []string{"assets/**"}},
	}}
	an := Default.Get("dead-code")
	fs, err := an.Run(Input{Root: root, Reg: reg, Files: []string{"src/a/a.py", "src/b/b.py", "src/orphan/o.py", "assets/icon.png"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 || fs[0].Component != "orphan" {
		t.Errorf("findings = %+v, want only orphan", fs)
	}
}

// god-hubs judges dependencies only: a concept that is far larger and more
// branchy than the rest, but that nothing imports and that imports nothing,
// is not a hub. File and function size are the size limits' job.
func TestGodHubsIgnoresSize(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var big strings.Builder
	for i := 0; i < 3000; i++ {
		big.WriteString("if x and y:\n    pass\n")
	}
	reg := &registry.Registry{Version: 1}
	var files []string
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		f := "src/" + id + "/m.py"
		write(f, "x = 1\n")
		files = append(files, f)
		reg.Concepts = append(reg.Concepts, registry.Concept{ID: id, Paths: []string{"src/" + id + "/**"}})
	}
	for i := 0; i < 20; i++ {
		f := fmt.Sprintf("src/big/m%d.py", i)
		write(f, big.String())
		files = append(files, f)
	}
	reg.Concepts = append(reg.Concepts, registry.Concept{ID: "big", Paths: []string{"src/big/**"}})

	fs, err := Default.RunAll(Input{Root: root, Reg: reg, Files: files}, nil, []string{"god-hubs"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		t.Errorf("unexpected finding: %s", f.Message)
	}
}

// A runtime link or a kind exempts a concept from the dead-code analyzer.
func TestDeadCodeHonoursRuntimeLinksAndKinds(t *testing.T) {
	root := t.TempDir()
	var files []string
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "s"}}
	for _, id := range []string{"web", "api", "mig", "stray"} {
		p := filepath.Join(root, id, "x.py")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("X = 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, id+"/x.py")
		reg.Concepts = append(reg.Concepts, registry.Concept{ID: id, Paths: []string{id + "/**"}})
	}
	reg.Concepts[0].TalksTo = []registry.TalksTo{{To: "api", Via: "HTTP /api/jobs"}}
	reg.Concepts[2].Kind = registry.KindData
	fs, err := Default.Get("dead-code").Run(Input{Root: root, Reg: reg, Files: files})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 || fs[0].Component != "stray" {
		t.Fatalf("findings = %+v, want only stray", fs)
	}
	// The finding names the fix for a component reached over HTTP (arc-b81).
	if !strings.Contains(fs[0].Message, `declare that with talks_to on concept "stray"`) {
		t.Errorf("message does not name talks_to: %s", fs[0].Message)
	}
}

// TestDeadCodeSkipsPackageScripts guards arc-8qb: a component holding a
// file a package.json script runs (node tools/x.mjs) is an entry point, as
// is one holding a script with a shebang line (arc-jt6).
func TestDeadCodeSkipsPackageScripts(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"package.json":        `{"scripts": {"icons": "node tools/gen-icons.mjs"}}`,
		"tools/gen-icons.mjs": "import fs from 'node:fs'\n",
		"cron/run.py":         "#!/usr/bin/env python3\n",
		"cron/helper.py":      "X = 1\n",
		"stray/s.mjs":         "export const s = 1\n",
		"src/a.mjs":           "export const a = 1\n",
	}
	var list []string
	for p, c := range files {
		fp := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fp, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
		list = append(list, p)
	}
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "s"}, Concepts: []registry.Concept{
		{ID: "tools", Paths: []string{"tools/**"}}, {ID: "cron", Paths: []string{"cron/**"}}, {ID: "stray", Paths: []string{"stray/**"}}, {ID: "src", Paths: []string{"src/**"}},
	}}
	fs, err := Default.Get("dead-code").Run(Input{Root: root, Reg: reg, Files: list})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, f.Component)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "src,stray" {
		t.Errorf("dead = %v, want src and stray", got)
	}
}

// TestGodHubsNamedException guards arc-ejd4: a concept declaring hub: "<reason>"
// skips the AUDIT-HUBS fan-in finding, still gets judged on fan-out, and an
// unnamed hub is still reported.
func TestGodHubsNamedException(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"src/shared/s.py": "X = 1\n",
		"src/other/o.py":  "Y = 2\n",
		"src/a/a.py":      "from src.shared import s\nfrom src.other import o\n",
		"src/b/b.py":      "from src.shared import s\nfrom src.other import o\n",
		"src/c/c.py":      "from src.shared import s\nfrom src.other import o\n",
		"src/d/d.py":      "from src.shared import s\nfrom src.other import o\n",
		"src/e/e.py":      "from src.shared import s\nfrom src.other import o\n",
		"src/f/f.py":      "Z = 3\n",
		"src/g/g.py":      "W = 4\n",
	}
	var list []string
	for p, c := range files {
		fp := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(fp), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fp, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
		list = append(list, p)
	}
	reason := "starts the server for all tool groups"
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "d"}, Concepts: []registry.Concept{
		{ID: "shared", Paths: []string{"src/shared/**"}, Hub: &reason},
		{ID: "other", Paths: []string{"src/other/**"}},
		{ID: "a", Paths: []string{"src/a/**"}},
		{ID: "b", Paths: []string{"src/b/**"}},
		{ID: "c", Paths: []string{"src/c/**"}},
		{ID: "d", Paths: []string{"src/d/**"}},
		{ID: "e", Paths: []string{"src/e/**"}},
		{ID: "f", Paths: []string{"src/f/**"}},
		{ID: "g", Paths: []string{"src/g/**"}},
	}}
	fs, err := Default.Get("god-hubs").Run(Input{Root: root, Reg: reg, Files: list})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs) != 1 || fs[0].Component != "other" || !strings.Contains(fs[0].Message, "fan-in") {
		t.Fatalf("findings = %+v, want only fan-in on unnamed hub other", fs)
	}

	// Fan-out on the named hub is still reported (7 > 3x median 2 = 6).
	if err := os.WriteFile(filepath.Join(root, "src/shared/s.py"),
		[]byte("from src.a import a\nfrom src.b import b\nfrom src.c import c\nfrom src.d import d\nfrom src.e import e\nfrom src.f import f\nfrom src.g import g\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs, err = Default.Get("god-hubs").Run(Input{Root: root, Reg: reg, Files: list})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		kind := "fan-in"
		if strings.Contains(f.Message, "fan-out") {
			kind = "fan-out"
		}
		got = append(got, f.Component+":"+kind)
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "other:fan-in,shared:fan-out" {
		t.Fatalf("findings = %v, want other:fan-in,shared:fan-out", got)
	}
}
