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
