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

// TestShebangComponentNotDead guards arc-jt6: a component holding a script
// with a shebang line is run directly, so it is not dead; a component of
// plain library code nothing imports still is.
func TestShebangComponentNotDead(t *testing.T) {
	r := newRepo(t, `version: 1
system: {name: demo, summary: Demo.}
ignore: [".arch/**", "ARCHITECTURE.md"]
concepts:
  - {id: tools, name: Tools, summary: Tools., paths: ["tools/**"]}
  - {id: lib, name: Lib, summary: Lib., paths: ["lib/**"]}
  - {id: other, name: Other, summary: Other., paths: ["other/**"]}
`)
	r.write("tools/backup.py", "#!/usr/bin/env python3\nimport os\n\nprint(os.getcwd())\n")
	r.write("tools/helper.py", "def f():\n    return 1\n")
	r.write("lib/util.py", "def g():\n    return 2\n")
	r.write("other/x.py", "def h():\n    return 3\n")
	r.render()
	r.commitAll("base")
	got := deadFindings(r.gate("all"))
	if strings.Contains(got, `"tools"`) {
		t.Errorf("component with a shebang script was flagged dead:\n%s", got)
	}
	if !strings.Contains(got, `"lib"`) {
		t.Errorf("library component nothing imports should still be dead, got:\n%s", got)
	}
}

// TestNewComponentDeadWarnsInCommit guards arc-m97: a component whose files
// are all added in the commit gets an AUDIT-DEAD warning from the
// pre-commit gate, and the pull-request gate still blocks it.
func TestNewComponentDeadWarnsInCommit(t *testing.T) {
	r := deadRepo(t)
	reg := `version: 1
system: {name: demo, summary: Demo.}
ignore: [".arch/**", "go.mod", "ARCHITECTURE.md"]
concepts:
  - {id: lone, name: Lone, summary: Lone., paths: ["lone/**"]}
  - {id: store, name: Store, summary: Store., paths: ["store/**"]}
  - {id: web, name: Web, summary: Web., paths: ["web/**"]}
  - {id: fresh, name: Fresh, summary: Fresh., reason: New., paths: ["fresh/**"]}
`
	r.write(".arch/registry.yaml", reg)
	r.write("fresh/fresh.go", "package fresh\n\nfunc F() int { return 1 }\n")
	r.render()
	r.git("add", "-A")
	var sev []string
	for _, f := range r.gate("staged").Findings {
		if strings.Contains(f.Message, "AUDIT-DEAD") && strings.Contains(f.Message, `"fresh"`) {
			sev = append(sev, string(f.Severity))
		}
	}
	if strings.Join(sev, ",") != string(Warning) {
		t.Fatalf("staged: fresh AUDIT-DEAD severities = %v, want one warning", sev)
	}
	r.commitAll("add fresh")
	sev = nil
	for _, f := range r.gate("main~1").Findings {
		if strings.Contains(f.Message, "AUDIT-DEAD") && strings.Contains(f.Message, `"fresh"`) {
			sev = append(sev, string(f.Severity))
		}
	}
	if strings.Join(sev, ",") != string(Error) {
		t.Fatalf("--base: fresh AUDIT-DEAD severities = %v, want one error", sev)
	}
	// A dead component that already had committed files still blocks
	// when newly dead (TestNewlyDeadFails covers web/store).
}
