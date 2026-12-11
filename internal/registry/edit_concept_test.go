package registry

import (
	"strings"
	"testing"
)

func TestAddConceptEmptyList(t *testing.T) {
	in := "version: 1\nsystem: {name: x, summary: X.}\nconcepts: []\n\n# boundaries below\nboundaries: []\n"
	out, err := AddConcept([]byte(in), Concept{ID: "a", Name: "A", Summary: "A.", Reason: "r", Paths: []string{"a/**"}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(out)
	if err != nil {
		t.Fatalf("result does not parse: %v\n%s", err, out)
	}
	if len(r.Concepts) != 1 || r.Concepts[0].ID != "a" || !strings.Contains(string(out), "# boundaries below") {
		t.Errorf("got:\n%s", out)
	}
}

// TestPromoteConcept guards arc-fkf: promote fills the fields, drops draft
// and leaves other entries and comments alone.
func TestPromoteConcept(t *testing.T) {
	in := `version: 1
# the concepts
concepts:
  # proposed by scan
  - id: "app"
    name: "App"
    summary: TODO
    paths: ["app/*"]
    kind: entrypoint # app.py is run directly; confirm or remove
    draft: true
  - id: lib # shared
    name: Lib
    summary: Shared helpers
    reason: Used by app
    paths: ["lib/**"]

limits:
  file_lines: 1000 # keep short
`
	out, err := PromoteConcept([]byte(in), "app", Concept{Summary: "The command: runs jobs.", Reason: "Entry point"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	c := r.Concept("app")
	if c.Draft || c.Summary != "The command: runs jobs." || c.Reason != "Entry point" || c.Kind != "entrypoint" || len(r.Concepts) != 2 {
		t.Errorf("got %+v\n%s", c, out)
	}
	for _, keep := range []string{"# the concepts", "# proposed by scan", "- id: lib # shared", "file_lines: 1000 # keep short", `paths: ["lib/**"]`} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("lost %q:\n%s", keep, out)
		}
	}
	if _, err := PromoteConcept(out, "app", Concept{Summary: "x"}); err == nil || !strings.Contains(err.Error(), "not a draft") {
		t.Errorf("second promote: %v", err)
	}
	if _, err := PromoteConcept(out, "nope", Concept{Summary: "x"}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("unknown id: %v", err)
	}
}
