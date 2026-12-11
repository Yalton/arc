package gate

import (
	"strings"
	"testing"
)

// deadRepo is a committed repository where lone is dead at the base
// revision (no concept imports in or out), and web imports store.
func deadRepo(t *testing.T) *testRepo {
	t.Helper()
	r := newRepo(t, `version: 1
system: {name: demo, summary: Demo.}
ignore: [".arch/**", "go.mod", "ARCHITECTURE.md"]
concepts:
  - {id: lone, name: Lone, summary: Lone., paths: ["lone/**"]}
  - {id: store, name: Store, summary: Store., paths: ["store/**"]}
  - {id: web, name: Web, summary: Web., paths: ["web/**"]}
`)
	r.write("go.mod", "module example.com/m\n\ngo 1.22\n")
	r.write("lone/lone.go", "package lone\n\nfunc F() int { return 1 }\n")
	r.write("store/store.go", "package store\n\nfunc Get() int { return 1 }\n")
	r.write("web/web.go", "package web\n\nimport \"example.com/m/store\"\n\nfunc F() int { return store.Get() }\n")
	r.render()
	r.commitAll("base")
	return r
}

func deadFindings(rep *Report) string {
	var s []string
	for _, f := range rep.Findings {
		if strings.Contains(f.Message, "AUDIT-DEAD") {
			s = append(s, f.String())
		}
	}
	return strings.Join(s, "\n")
}

// TestDeadGrowthPasses guards arc-dtb: a component already dead at the base
// revision does not fail the gate because a change adds files to it, code
// or not.
func TestDeadGrowthPasses(t *testing.T) {
	r := deadRepo(t)
	if got := deadFindings(r.gate("all")); !strings.Contains(got, `"lone"`) {
		t.Fatalf("fixture: lone should be dead on the whole tree, got:\n%s", got)
	}
	r.write("lone/more.go", "package lone\n\nfunc G() int { return 2 }\n")
	r.write("lone/notes.txt", "notes\n")
	r.git("add", "-A")
	if got := deadFindings(r.gate("staged")); got != "" {
		t.Errorf("adding files to an already-dead component failed the gate:\n%s", got)
	}
	r.commitAll("grow lone")
	if got := deadFindings(r.gate("main~1")); got != "" {
		t.Errorf("--base: adding files to an already-dead component failed the gate:\n%s", got)
	}
}

// TestNewlyDeadFails: a component that becomes dead in the change still fails.
func TestNewlyDeadFails(t *testing.T) {
	r := deadRepo(t)
	r.write("web/web.go", "package web\n\nfunc F() int { return 1 }\n")
	r.git("add", "-A")
	got := deadFindings(r.gate("staged"))
	if !strings.Contains(got, `"web"`) || !strings.Contains(got, `"store"`) {
		t.Errorf("components made dead by the change passed the gate, findings:\n%s", got)
	}
	if strings.Contains(got, `"lone"`) {
		t.Errorf("lone was already dead and should be excused, findings:\n%s", got)
	}
}
