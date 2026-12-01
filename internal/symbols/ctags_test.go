package symbols

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCtagsFunctionSpans_PythonAndCSharp(t *testing.T) {
	if UniversalCtagsBin() == "" {
		t.Skip("Universal Ctags not installed")
	}

	py := []byte(`def short_fn():
    return 1

def long_fn(x):
    a = x + 1
    b = a + 2
    c = b + 3
    return c
`)
	spans, ok := CtagsFunctionSpans("pkg/mod.py", py)
	if !ok {
		t.Fatal("expected CtagsFunctionSpans to succeed")
	}
	found := map[string]FunctionSpan{}
	for _, sp := range spans {
		found[sp.Name] = sp
	}
	if sp, ok := found["long_fn"]; !ok || sp.Lines < 5 {
		t.Errorf("expected long_fn span >= 5 lines, got %+v (all: %+v)", sp, spans)
	}

	cs := []byte(`public class Combat {
    public int Hit(int dmg) {
        int a = dmg;
        int b = a * 2;
        return b;
    }
}
`)
	csSpans, ok := CtagsFunctionSpans("Combat.cs", cs)
	if !ok {
		t.Fatal("expected CtagsFunctionSpans on C# to succeed")
	}
	var gotHit bool
	for _, sp := range csSpans {
		if sp.Name == "Combat.Hit" && sp.Lines >= 4 {
			gotHit = true
		}
	}
	if !gotHit {
		t.Errorf("expected Combat.Hit span >= 4 lines, got %+v", csSpans)
	}
}

func TestCtagsSymbols_RustFallback(t *testing.T) {
	if UniversalCtagsBin() == "" {
		t.Skip("Universal Ctags not installed")
	}
	root := t.TempDir()
	rs := "pub struct Engine {}\npub fn tick() {}\n"
	if err := os.WriteFile(filepath.Join(root, "engine.rs"), []byte(rs), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := CtagsSymbols(root, []string{"engine.rs"})
	if err != nil {
		t.Fatalf("CtagsSymbols: %v", err)
	}
	if len(got["engine.rs"]) == 0 {
		t.Errorf("expected Rust symbols via ctags, got %+v", got)
	}
}
