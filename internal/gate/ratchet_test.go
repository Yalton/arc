package gate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

func TestSize_OneWayRatchet(t *testing.T) {
	root := t.TempDir()
	// Clean limit: 5 lines. Legacy file baselined at 10 lines.
	if err := SaveBaseline(root, Baseline{
		Version: 1,
		Files: map[string]FileBaseline{
			"legacy.py": {Lines: 10, MaxFuncLines: 6},
		},
	}); err != nil {
		t.Fatal(err)
	}

	writeLines := func(n int) {
		t.Helper()
		lines := make([]string, n)
		for i := range lines {
			lines[i] = "x = 1"
		}
		if err := os.WriteFile(filepath.Join(root, "legacy.py"), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	reg := &registry.Registry{Limits: registry.Limits{FileLines: 5, FunctionLines: 4}}

	// 1. Editing legacy file while staying <= 10 lines passes (with Info notice).
	writeLines(10)
	rep, err := Run(&Context{
		Root: root,
		Reg:  reg,
		Changes: &gitx.ChangeSet{
			Files: []gitx.FileChange{{Path: "legacy.py", Status: gitx.Modified, Added: []gitx.Line{{Num: 1, Text: "x = 1"}}}},
		},
	}, []string{"size"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 0 {
		t.Fatalf("expected 0 errors when staying at baselined ceiling, got %+v", rep.Findings)
	}

	// 2. Growing legacy file to 11 lines (> 10 ceiling) hard-fails!
	writeLines(11)
	rep, err = Run(&Context{
		Root: root,
		Reg:  reg,
		Changes: &gitx.ChangeSet{
			Files: []gitx.FileChange{{Path: "legacy.py", Status: gitx.Modified, Added: []gitx.Line{{Num: 11, Text: "x = 1"}}}},
		},
	}, []string{"size"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 1 || rep.Findings[0].Entry != "ratchet.file_lines" {
		t.Fatalf("expected ratchet.file_lines error, got %+v", rep.Findings)
	}
}
