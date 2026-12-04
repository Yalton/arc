package gate

import (
	"fmt"
	"strings"
	"testing"
)

// hubRepo is a committed repository whose store package is imported by
// six handler packages, which makes store a god-hub at the base revision.
func hubRepo(t *testing.T) *testRepo {
	t.Helper()
	var reg strings.Builder
	reg.WriteString("version: 1\nsystem: {name: demo, summary: Demo.}\n")
	reg.WriteString("ignore: [\"*.md\", \".arch/**\", \"go.mod\"]\nconcepts:\n")
	reg.WriteString("  - {id: store, name: Store, summary: Store., paths: [\"store/**\"]}\n")
	for i := 1; i <= 7; i++ {
		fmt.Fprintf(&reg, "  - {id: h%d, name: H%d, summary: H%d., paths: [\"h%d/**\"]}\n", i, i, i, i)
	}
	r := newRepo(t, reg.String())
	r.write("go.mod", "module example.com/m\n\ngo 1.22\n")
	r.write("store/store.go", "package store\n\nfunc Get() int { return 1 }\n\nfunc Unused() int { return 2 }\n")
	for i := 1; i <= 6; i++ {
		r.write(fmt.Sprintf("h%d/h.go", i), fmt.Sprintf("package h%d\n\nimport \"example.com/m/store\"\n\nfunc F() int { return store.Get() }\n", i))
	}
	r.write("h7/h.go", "package h7\n\nfunc F() int { return 7 }\n")
	r.render()
	r.commitAll("base")
	return r
}

func hubFindings(rep *Report) string {
	var s []string
	for _, f := range rep.Findings {
		if strings.Contains(f.Message, "AUDIT-HUBS") {
			s = append(s, f.String())
		}
	}
	return strings.Join(s, "\n")
}

// TestHubDeletionPasses guards arc-8oq: deleting code from a module that is
// already a hub at the base revision does not fail the gate.
func TestHubDeletionPasses(t *testing.T) {
	r := hubRepo(t)
	if got := hubFindings(r.gate("all")); !strings.Contains(got, `god-hub "store"`) {
		t.Fatalf("fixture: store should be a hub on the whole tree, got:\n%s", got)
	}
	r.write("store/store.go", "package store\n\nfunc Get() int { return 1 }\n")
	r.git("add", "-A")
	if got := hubFindings(r.gate("staged")); got != "" {
		t.Errorf("deleting from an existing hub failed the gate:\n%s", got)
	}
	if got := hubFindings(r.gate("working")); got != "" {
		t.Errorf("working tree: deleting from an existing hub failed the gate:\n%s", got)
	}
}

// TestHubGrowthFails: a change that adds an importer to a hub still fails.
func TestHubGrowthFails(t *testing.T) {
	r := hubRepo(t)
	r.write("h7/h.go", "package h7\n\nimport \"example.com/m/store\"\n\nfunc F() int { return store.Get() }\n")
	r.git("add", "-A")
	if got := hubFindings(r.gate("staged")); !strings.Contains(got, `god-hub "store" has fan-in 7`) {
		t.Errorf("new importer of a hub passed the gate, findings:\n%s", got)
	}
}

// TestHubComparedWithBaseRef: on a branch judged with --base, an edit to the
// hub passes, and the base is the merge-base, not the branch tip.
func TestHubComparedWithBaseRef(t *testing.T) {
	r := hubRepo(t)
	r.git("checkout", "-q", "-b", "feature")
	r.write("store/store.go", "package store\n\nfunc Get() int { return 1 }\n")
	r.commitAll("drop Unused")
	if got := hubFindings(r.gate("main")); got != "" {
		t.Errorf("--base main: deleting from an existing hub failed:\n%s", got)
	}
}
