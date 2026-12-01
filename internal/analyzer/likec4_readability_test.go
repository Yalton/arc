package analyzer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLikeC4Readability_All5Invariants(t *testing.T) {
	root := t.TempDir()
	badC4 := `model {
  app = system 'app' {
    n1 = component 'N1'
    n2 = component 'N2'
    n3 = component 'N3'
    n4 = component 'N4'
    n5 = component 'N5'
    n6 = component 'N6'
    n7 = component 'N7'
    n8 = component 'N8'
    n9 = component 'N9'
    n10 = component 'N10'
    n11 = component 'N11'
  }
  app.n1 -> app.n2
  app.n1 -> app.n3
  app.n1 -> app.n4
  app.n1 -> app.n5
  app.n1 -> app.n6
  app.n1 -> app.n7
  app.n1 -> app.n8
  app.n2 -> app.n3
  app.n2 -> app.n4
  app.n2 -> app.n5
  app.n2 -> app.n6
  app.n2 -> app.n7
  app.n2 -> app.n8
  app.n3 -> app.n4
  app.n3 -> app.n5
  app.n3 -> app.n6
  app.n3 -> app.n7
}
views {
  view messy {
    include *
    include app.n1.*
  }
}
`
	rel := "architecture/app.c4"
	p := filepath.Join(root, filepath.FromSlash(rel))
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, []byte(badC4), 0o644)

	fs, err := Default.RunAll(Input{Root: root, Files: []string{rel}}, nil, []string{"likec4-readability"})
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	codes := map[string]bool{}
	for _, f := range fs {
		codes[f.Code] = true
	}
	for _, want := range []string{
		"ARCH-READABILITY:R-NODES",
		"ARCH-READABILITY:R-EDGES",
		"ARCH-READABILITY:R-HUB",
		"ARCH-READABILITY:R-LEVELS",
		"ARCH-READABILITY:R-LAYOUT",
	} {
		if !codes[want] {
			t.Errorf("missing readability violation %s (got: %+v)", want, fs)
		}
	}
}
