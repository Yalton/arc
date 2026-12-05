package analyzer

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// untestedIDs runs the untested-components analyzer over files and returns
// the flagged component ids. ignore mirrors the globs `arc init` writes, so
// the test files are hidden from placement as in a real enrolment.
func untestedIDs(t *testing.T, files map[string]string, concepts []registry.Concept) []string {
	t.Helper()
	root := t.TempDir()
	var list []string
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		list = append(list, rel)
	}
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "demo"}, Concepts: concepts,
		Ignore: []string{"**/Tests/**", "**/*Tests.cs", "**/test_*.py", "**/*_test.go", "tests/**"}}
	out, err := untestedAnalyzer{}.Run(Input{Root: root, Reg: reg, Files: list})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, f := range out {
		ids = append(ids, f.Component)
	}
	sort.Strings(ids)
	return ids
}

func concept(id string, paths ...string) registry.Concept {
	return registry.Concept{ID: id, Name: id, Summary: id + ".", Paths: paths}
}

// A C# Tests/ project outside src/, hidden by the default ignore globs,
// still tests the components it names (arc-zhu: InNetwork).
func TestUntestedSeesIgnoredCSharpTestsProject(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/Domain/Money.cs":            "namespace Game.Domain;\n",
		"src/Net/Peer.cs":                "namespace Game.Net;\n",
		"src/Ui/Hud.cs":                  "namespace Game.Ui;\n",
		"Tests/Game.Tests/MoneyTests.cs": "using Game.Domain;\nusing Xunit;\n",
		"Tests/Game.Tests/PeerTests.cs":  "using Xunit;\npublic class PeerTests {}\n",
	}, []registry.Concept{concept("domain", "src/Domain/**"), concept("net", "src/Net/**"), concept("ui", "src/Ui/**")})
	if want := "ui"; len(got) != 1 || got[0] != want {
		t.Errorf("untested = %q, want only %q (domain by using, net by name stem)", got, want)
	}
}

// Rust sibling *_tests.rs files and inline #[cfg(test)] modules are tests.
func TestUntestedSeesRustSiblingAndInlineTests(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"src/worldgen/landscape.rs":       "pub fn land() {}\n",
		"src/worldgen/landscape_tests.rs": "use super::*;\n#[test] fn t() {}\n",
		"src/sim/save.rs":                 "pub fn save() {}\n#[cfg(test)]\nmod tests { #[test] fn t() {} }\n",
		"src/hydro/flow.rs":               "pub fn flow() {}\n",
	}, []registry.Concept{concept("worldgen", "src/worldgen/**"), concept("sim", "src/sim/**"), concept("hydro", "src/hydro/**")})
	if len(got) != 1 || got[0] != "hydro" {
		t.Errorf("untested = %q, want only hydro", got)
	}
}

// Python tests/ at the top level reach the package by import and by name.
func TestUntestedSeesTopLevelPythonTests(t *testing.T) {
	got := untestedIDs(t, map[string]string{
		"velma_dictate/client.py": "x = 1\n",
		"extension/main.js":       "var x\n",
		"tests/test_client.py":    "from velma_dictate import client\n",
	}, []registry.Concept{concept("velma-dictate", "velma_dictate/**"), concept("extension", "extension/**")})
	if len(got) != 1 || got[0] != "extension" {
		t.Errorf("untested = %q, want only extension", got)
	}
}
