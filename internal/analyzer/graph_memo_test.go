package analyzer

import (
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

// Within one RunAll the component graph is built once and shared, so the
// graph analyzers do not each re-parse every owned file's imports.
func TestComponentGraphBuiltOncePerRun(t *testing.T) {
	reg := &registry.Registry{
		Version: 1,
		Concepts: []registry.Concept{
			{ID: "a", Paths: []string{"src/a/**"}},
			{ID: "b", Paths: []string{"src/b/**"}},
		},
	}
	reads := 0
	in := Input{
		Root:  t.TempDir(),
		Reg:   reg,
		Files: []string{"src/a/a.py", "src/b/b.py"},
		ReadFile: func(rel string) ([]byte, bool, error) {
			reads++
			if rel == "src/a/a.py" {
				return []byte("from src.b import b\n"), true, nil
			}
			return []byte("x = 1\n"), true, nil
		},
		graph: &graphMemo{},
	}
	g1, err := buildComponentGraph(in)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := buildComponentGraph(in)
	if err != nil {
		t.Fatal(err)
	}
	if g1 != g2 {
		t.Error("second call rebuilt the graph")
	}
	if reads != 2 {
		t.Errorf("files read %d times, want 2 (once each)", reads)
	}

	in.graph = nil
	if g3, _ := buildComponentGraph(in); g3 == g1 {
		t.Error("graph shared without a memo")
	}
}
