package gate

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

func TestCheckStandards_HardcodingAndDuplicateInterface(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("src/core/ICombat.cs", "public interface ICombat { void Hit(); }\n")
	mustWrite("src/feature/DuplicateCombat.cs", "public interface ICombat { void Slash(); }\n")

	ctx := &Context{
		Root:  root,
		Reg:   &registry.Registry{},
		Files: []string{"src/core/ICombat.cs", "src/feature/DuplicateCombat.cs"},
		Changes: &gitx.ChangeSet{
			Files: []gitx.FileChange{
				{
					Path:   "src/feature/DuplicateCombat.cs",
					Status: gitx.Added,
					Added: []gitx.Line{
						{Num: 1, Text: "public interface ICombat { void Slash(); }"},
					},
				},
				{
					Path:   "src/client.go",
					Status: gitx.Modified,
					Added: []gitx.Line{
						{Num: 10, Text: `const url = "http://192.168.50.10:8080"`},
						{Num: 11, Text: `const dir = "/home/alice/project"`},
						{Num: 12, Text: `const model = "claude-3-5-sonnet-20241022"`},
						{Num: 13, Text: `const ok = "192.168.50.10" // arc:allow`},
					},
				},
			},
		},
	}

	rep, err := Run(ctx, []string{"standards"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 4 {
		t.Fatalf("Errors = %d, want 4 (findings: %+v)", rep.Errors, rep.Findings)
	}
	entries := map[string]bool{}
	for _, f := range rep.Findings {
		entries[f.Entry] = true
	}
	for _, want := range []string{
		"standards:hardcoded-ip",
		"standards:hardcoded-path",
		"standards:hardcoded-model",
		"standards:duplicate-interface",
	} {
		if !entries[want] {
			t.Errorf("missing finding %s (got: %+v)", want, rep.Findings)
		}
	}
}

func TestCheckStandards_InfrastructureSkipsHardcoding(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".fleet.json"), []byte(`{"types":["infrastructure"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := &Context{
		Root: root,
		Reg:  &registry.Registry{},
		Changes: &gitx.ChangeSet{
			Files: []gitx.FileChange{
				{
					Path:   "scripts/deploy.py",
					Status: gitx.Modified,
					Added:  []gitx.Line{{Num: 1, Text: `HOST = "192.168.50.10"`}},
				},
			},
		},
	}
	rep, err := Run(ctx, []string{"standards"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 0 {
		t.Fatalf("expected 0 errors for infrastructure repo, got %+v", rep.Findings)
	}
}
