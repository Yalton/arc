package gate

import (
	"strings"
	"testing"
)

// TestDraftsWarnOnlyWhenTouched guards arc-fkf: in diff modes the drafts
// warning appears only when the change touches the registry or a draft's
// files; --all lists every draft.
func TestDraftsWarnOnlyWhenTouched(t *testing.T) {
	r := newRepo(t, `version: 1
system: {name: demo, summary: Demo.}
ignore: [".arch/**", "ARCHITECTURE.md", "notes.txt"]
concepts:
  - {id: a, name: A, summary: A., paths: ["a/**"], draft: true}
  - {id: b, name: B, summary: B., paths: ["b/**"], draft: true}
`)
	r.write("a/x.py", "def f():\n    return 1\n")
	r.write("b/y.py", "def g():\n    return 2\n")
	r.render()
	r.commitAll("base")
	drafts := func(rep *Report) string {
		for _, f := range rep.Findings {
			if strings.HasPrefix(f.Message, "draft concepts: ") {
				return strings.SplitN(strings.TrimPrefix(f.Message, "draft concepts: "), ".", 2)[0]
			}
		}
		return ""
	}
	if got := drafts(r.gate("all")); got != "a, b" {
		t.Errorf("--all: %q", got)
	}
	r.write("notes.txt", "x\n")
	r.git("add", "-A")
	if got := drafts(r.gate("staged")); got != "" {
		t.Errorf("unrelated change: %q", got)
	}
	r.write("b/y.py", "def g():\n    return 3\n")
	r.git("add", "-A")
	if got := drafts(r.gate("staged")); got != "b" {
		t.Errorf("touching b: %q", got)
	}
}
