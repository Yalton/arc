package gate

import (
	"os"
	"path/filepath"
	"slices"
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
		Root:     root,
		Reg:      &registry.Registry{},
		Approved: true, // tests that arc:allow is honored when human-approved
		Files:    []string{"src/core/ICombat.cs", "src/feature/DuplicateCombat.cs"},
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
		"base:hardcoded-ip",
		"base:hardcoded-host-path",
		"base:hardcoded-model-id",
		"standards:duplicate-interface",
	} {
		if !entries[want] {
			t.Errorf("missing finding %s (got: %+v)", want, rep.Findings)
		}
	}

	// Without ARC_APPROVED=1, arc:allow does NOT bypass the rule!
	ctx.Approved = false
	rep2, err := Run(ctx, []string{"standards"})
	if err != nil {
		t.Fatalf("Run unapproved: %v", err)
	}
	if rep2.Errors != 5 {
		t.Fatalf("without Approved, expected 5 errors (including arc:allow line), got %d", rep2.Errors)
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

// A vendored minified bundle or lockfile is not the project's code, so the
// hardcoded-value rules do not fire on it (arc-x5y).
func TestCheckStandards_SkipsNotSourceFiles(t *testing.T) {
	root := t.TempDir()
	hit := []gitx.Line{{Num: 1, Text: `const u = "http://192.168.50.10:8080"`}}
	ctx := &Context{
		Root: root,
		Reg:  &registry.Registry{},
		Changes: &gitx.ChangeSet{Files: []gitx.FileChange{
			{Path: "internal/web/static/htmx.min.js", Status: gitx.Modified, Added: hit},
			{Path: "web/package-lock.json", Status: gitx.Modified, Added: hit},
			{Path: "model/estimate-audit.jsonl", Status: gitx.Modified, Added: []gitx.Line{{Num: 1, Text: `{"model":"claude-3-5-sonnet-20241022"}`}}},
			{Path: "src/client.go", Status: gitx.Modified, Added: hit},
		}},
	}
	rep, err := Run(ctx, []string{"standards"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 1 || rep.Findings[0].Path != "src/client.go" {
		t.Fatalf("only src/client.go may be flagged, got %+v", rep.Findings)
	}
}

// Rust test files and #[cfg(test)] blocks are test code, so the unwrap rule
// does not fire there (arc-dil).
func TestCheckStandards_SkipsRustTestCode(t *testing.T) {
	root := t.TempDir()
	src := "fn prod(x: Option<u8>) -> u8 {\n    x.unwrap()\n}\n\n#[cfg(test)]\nmod tests {\n    fn t() { Some(1).unwrap(); }\n}\n"
	for rel, body := range map[string]string{"src/lib.rs": src, "src/lib_tests.rs": "fn t() { Some(1).unwrap(); }\n"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[dependencies]\nbevy = \"0.14\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unwrap := func(n int) []gitx.Line { return []gitx.Line{{Num: n, Text: "x.unwrap();"}} }
	ctx := &Context{
		Root: root,
		Reg:  &registry.Registry{},
		Changes: &gitx.ChangeSet{Files: []gitx.FileChange{
			{Path: "src/lib.rs", Status: gitx.Modified, Added: append(unwrap(2), unwrap(7)...)},
			{Path: "src/lib_tests.rs", Status: gitx.Modified, Added: unwrap(1)},
		}},
	}
	rep, err := Run(ctx, []string{"standards"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 1 || rep.Findings[0].Path != "src/lib.rs" || rep.Findings[0].Line != 2 {
		t.Fatalf("only the production unwrap may fire, got %+v", rep.Findings)
	}
}

// The Bevy unwrap rule applies only to crates whose own Cargo.toml depends on
// bevy, so a plain crate in the same workspace is not judged by it (arc-bxj).
func TestCheckStandards_BevyUnwrapOnlyInBevyCrates(t *testing.T) {
	root := t.TempDir()
	for rel, body := range map[string]string{
		"Cargo.toml":              "[workspace]\nmembers = [\"crates/*\"]\n[workspace.dependencies]\nbevy = \"0.14\"\n",
		"crates/game/Cargo.toml":  "[package]\nname = \"game\"\n[dependencies]\nbevy = { workspace = true }\n",
		"crates/game/src/main.rs": "fn main() {\n    x.unwrap();\n}\n",
		"crates/layer/Cargo.toml": "[package]\nname = \"layer\"\n[dependencies]\nash = \"0.37\"\n",
		"crates/layer/src/lib.rs": "fn f() {\n    x.unwrap();\n}\n",
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	line := []gitx.Line{{Num: 2, Text: "    x.unwrap();"}}
	ctx := &Context{
		Root: root,
		Reg:  &registry.Registry{},
		Changes: &gitx.ChangeSet{Files: []gitx.FileChange{
			{Path: "crates/game/src/main.rs", Status: gitx.Added, Added: line},
			{Path: "crates/layer/src/lib.rs", Status: gitx.Added, Added: line},
		}},
	}
	rep, err := Run(ctx, []string{"standards"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Errors != 1 || rep.Findings[0].Path != "crates/game/src/main.rs" {
		t.Fatalf("only the bevy crate's unwrap may fire, got %+v", rep.Findings)
	}
}

// An SSRF guard's blocklist names the RFC 1918 blocks; that names no host, so
// base:hardcoded-ip leaves it. A host address, a specific subnet and a /32 in
// those ranges still match (arc-z0r).
func TestCheckStandards_HardcodedIPSkipsReservedBlocks(t *testing.T) {
	host := "10.1." + "2.3"
	subnet := "192.168." + "50.0/24"
	single := "172.16." + "4.5/32"
	wrongPrefix := "10.0." + "0.0/80"
	ctx := &Context{
		Root: t.TempDir(),
		Reg:  &registry.Registry{},
		Changes: &gitx.ChangeSet{Files: []gitx.FileChange{{
			Path:   "src/lib/net/ssrf-guard.ts",
			Status: gitx.Modified,
			Added: []gitx.Line{
				{Num: 1, Text: `  '10.0.0.0/8', // private`},
				{Num: 2, Text: `  '172.16.0.0/12', '192.168.0.0/16',`},
				{Num: 3, Text: `const upstream = "http://` + host + `:8080"`},
				{Num: 4, Text: `const lab = '` + subnet + `'`},
				{Num: 5, Text: `const one = '` + single + `'`},
				{Num: 6, Text: `const both = ['10.0.0.0/8', '` + host + `']`},
				{Num: 7, Text: `const wide = '` + wrongPrefix + `'`},
			},
		}}},
	}
	rep, err := Run(ctx, []string{"standards"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	var got []int
	for _, f := range rep.Findings {
		if f.Entry == "base:hardcoded-ip" {
			got = append(got, f.Line)
		}
	}
	if want := []int{3, 4, 5, 6, 7}; !slices.Equal(got, want) {
		t.Fatalf("base:hardcoded-ip lines = %v, want %v", got, want)
	}
}
