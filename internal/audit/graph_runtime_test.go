package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func runtimeReg() *registry.Registry {
	return &registry.Registry{Version: 1, System: registry.System{Name: "voice"}, Concepts: []registry.Concept{
		{ID: "daemon", Name: "Daemon", Paths: []string{"daemon/**"}, TalksTo: []registry.TalksTo{{To: "extension", Via: "D-Bus"}}},
		{ID: "extension", Name: "Extension", Paths: []string{"extension/**"}},
		{ID: "migrations", Name: "Migrations", Paths: []string{"migrations/**"}, Kind: registry.KindData},
		{ID: "stray", Name: "Stray", Paths: []string{"stray/**"}},
	}}
}

// AUDIT-DEAD: a runtime link exempts both ends, a kind exempts its concept,
// and a concept with neither is still reported.
func TestDeadHonoursRuntimeLinksAndKinds(t *testing.T) {
	root := t.TempDir()
	files := []string{"daemon/d.py", "extension/e.py", "migrations/m.py", "stray/s.py"}
	for _, f := range files {
		writeFixture(t, root, f, "X = 1\n")
	}
	dead := func(reg *registry.Registry) string {
		g, err := BuildGraph(root, reg, files)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, f := range g.Findings {
			if f.Code == "AUDIT-DEAD" {
				ids = append(ids, f.Path)
			}
		}
		return strings.Join(ids, ",")
	}
	if got := dead(runtimeReg()); got != "stray" {
		t.Errorf("dead = %q, want only stray", got)
	}
	plain := runtimeReg()
	plain.Concepts[0].TalksTo = nil
	plain.Concepts[2].Kind = ""
	if got := dead(plain); got != "daemon,extension,migrations,stray" {
		t.Errorf("without talks_to/kind dead = %q, want all four", got)
	}
}

// Runtime links never feed cycles, layers or hubs: a link both ways between
// two concepts is no import cycle, and a denied boundary is not violated.
func TestRuntimeLinksStayOutOfImportAudits(t *testing.T) {
	root := t.TempDir()
	files := []string{"a/a.py", "b/b.py"}
	for _, f := range files {
		writeFixture(t, root, f, "X = 1\n")
	}
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "s"},
		Concepts: []registry.Concept{
			{ID: "a", Paths: []string{"a/**"}, TalksTo: []registry.TalksTo{{To: "b", Via: "HTTP"}}},
			{ID: "b", Paths: []string{"b/**"}, TalksTo: []registry.TalksTo{{To: "a", Via: "HTTP"}}},
		},
		Boundaries: []registry.Boundary{{ID: "no", From: []string{"a"}, Deny: []string{"b"}}},
	}
	g, err := BuildGraph(root, reg, files)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Findings) != 0 || len(g.Runtime) != 2 {
		t.Errorf("findings = %+v runtime = %+v", g.Findings, g.Runtime)
	}
	for _, n := range g.Nodes {
		if n.FanIn != 0 || n.FanOut != 0 {
			t.Errorf("%s fan %d/%d: runtime links must not count", n.ID, n.FanIn, n.FanOut)
		}
	}
}

func TestRenderLikeC4RuntimeRelation(t *testing.T) {
	g := &GraphReport{System: "voice",
		Nodes:   []GraphNode{{ID: "daemon", Name: "Daemon"}, {ID: "extension", Name: "Extension"}},
		Edges:   []GraphEdge{{From: "daemon", To: "extension", Count: 3}},
		Runtime: []RuntimeEdge{{From: "daemon", To: "extension", Via: "D-Bus"}, {From: "extension", To: "daemon", Via: "HTTP /api/it's"}},
	}
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "voice"}}
	got := RenderLikeC4(reg, g)
	golden(t, "likec4_runtime.c4", got)
	// the import edge is still drawn next to the runtime relation
	if !strings.Contains(got, "imports (3)") || !strings.Contains(got, "runtime: D-Bus") {
		t.Errorf("want both import and runtime relation:\n%s", got)
	}
	reg.System.LikeC4 = &registry.LikeC4{Extends: "ops.voice"}
	if x := RenderLikeC4(reg, g); !strings.Contains(x, "ops.voice.voice.daemon -[uses]-> ops.voice.voice.extension {\n    title 'D-Bus'\n    description 'runtime: D-Bus'") {
		t.Errorf("extends prefix missing on runtime relation:\n%s", x)
	}
}

// Without runtime links the output has no trace of them.
func TestRenderLikeC4NoRuntimeUnchanged(t *testing.T) {
	g := placeGraph()
	reg := &registry.Registry{Version: 1, System: registry.System{Name: "sundering"}}
	if got := RenderLikeC4(reg, g); strings.Contains(got, "runtime") || strings.Contains(got, "metadata") {
		t.Errorf("unexpected runtime output:\n%s", got)
	}
}

// Runtime-only links group components in views like import links do.
func TestRuntimeLinksGroupViews(t *testing.T) {
	var nodes []GraphNode
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		nodes = append(nodes, GraphNode{ID: id, Name: id})
	}
	edges := withRuntimeForViews(nil, []RuntimeEdge{{From: "a", To: "l", Via: "cron"}})
	shared := false
	for _, p := range partitionViews(nodes, edges) {
		has := map[string]bool{}
		for _, id := range p.all() {
			has[id] = true
		}
		if has["a"] && has["l"] {
			shared = true
		}
	}
	if !shared {
		t.Error("a and l are runtime-linked but share no view")
	}
	if edges2 := withRuntimeForViews([]GraphEdge{{From: "a", To: "l", Count: 2}}, []RuntimeEdge{{From: "a", To: "l", Via: "x"}}); len(edges2) != 1 {
		t.Errorf("same-pair runtime link should not double an import edge: %+v", edges2)
	}
}

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
