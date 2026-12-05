package audit

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Yalton/arc/internal/registry"
)

func TestRenderLikeC4_StandaloneGrammarNestedViewsAndConfig(t *testing.T) {
	reg := &registry.Registry{
		Version: 1,
		System:  registry.System{Name: "sundering", Summary: "Tactical roguelite"},
	}
	g := &GraphReport{
		System: "sundering",
		Nodes: []GraphNode{
			{ID: "combat", Name: "Combat", Summary: "Combat loop", FileCount: 15, SymbolCount: 60},
			{ID: "core", Name: "Core", Summary: "Shared types", FileCount: 4, SymbolCount: 12},
		},
		Edges: []GraphEdge{
			{From: "combat", To: "core", Count: 7},
		},
	}

	c4 := RenderLikeC4(reg, g)
	for _, want := range []string{
		"sundering.combat -[uses]-> sundering.core",
		"autoLayout TopBottom",
		"view sundering_combat of sundering.combat",
		"autoLayout LeftRight",
	} {
		if !strings.Contains(c4, want) {
			t.Errorf("RenderLikeC4 missing %q in:\n%s", want, c4)
		}
	}

	dir := t.TempDir()
	outPath := filepath.Join(dir, "architecture", "sundering.c4")
	if err := WriteLikeC4(outPath, c4, ""); err != nil {
		t.Fatalf("WriteLikeC4: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "architecture", "likec4.config.json")); err != nil {
		t.Errorf("expected likec4.config.json next to .c4: %v", err)
	}
	raw, _ := os.ReadFile(outPath)
	if ExtractGeneratedLikeC4(string(raw)) != c4 {
		t.Errorf("ExtractGeneratedLikeC4 did not round-trip")
	}
	checkBaseGrammar(t, c4, filepath.Join(dir, "architecture"))
}

// checkBaseGrammar guards arc-dy8: arc's output defines no specification
// block of its own, every element and relationship kind it uses comes from
// the base grammar, and _spec.c4 holds that grammar (with the deployment
// node kinds a repo's hand-written deployment block needs).
func checkBaseGrammar(t *testing.T, c4, dir string) {
	t.Helper()
	if strings.Contains(c4, "specification") {
		t.Errorf("RenderLikeC4 defines its own specification block")
	}
	spec, err := os.ReadFile(filepath.Join(dir, LikeC4SpecFile))
	if err != nil {
		t.Fatalf("no %s: %v", LikeC4SpecFile, err)
	}
	for _, want := range []string{"deploymentNode environment", "deploymentNode node", "element database"} {
		if !strings.Contains(string(spec), want) {
			t.Errorf("%s lacks %q", LikeC4SpecFile, want)
		}
	}
	for _, m := range regexp.MustCompile(`= (\w+) '`).FindAllStringSubmatch(c4, -1) {
		if !regexp.MustCompile(`(?m)^\s*element ` + m[1] + `\b`).Match(spec) {
			t.Errorf("element kind %q is not in the base grammar", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`-\[(\w+)\]->`).FindAllStringSubmatch(c4, -1) {
		if !regexp.MustCompile(`(?m)^\s*relationship ` + m[1] + `\b`).Match(spec) {
			t.Errorf("relationship kind %q is not in the base grammar", m[1])
		}
	}
}

// TestLikeC4SpecLeftAloneWithoutHeader: a _spec.c4 the repo maintains by
// hand (no arc header) is never overwritten.
func TestLikeC4SpecLeftAloneWithoutHeader(t *testing.T) {
	dir := t.TempDir()
	own := "specification { element thing }\n"
	if err := os.WriteFile(filepath.Join(dir, LikeC4SpecFile), []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EnsureLikeC4Spec(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, LikeC4SpecFile)); string(got) != own {
		t.Errorf("hand-maintained %s was rewritten", LikeC4SpecFile)
	}
}

// TestLikeC4ConfigNamedAfterSystem guards arc-4d6: in a linked worktree the
// folder above architecture/ is the worktree's name, not the project's.
func TestLikeC4ConfigNamedAfterSystem(t *testing.T) {
	for _, c := range []struct{ system, want string }{
		{"Agora", "agora"},
		{"my proj", "my-proj"},
		{"", "slices-1-3"},
	} {
		dir := filepath.Join(t.TempDir(), ".worktrees", "slices-1-3", "architecture")
		if err := WriteLikeC4(filepath.Join(dir, "x.c4"), "// arc:likec4:begin\n// arc:likec4:end\n", c.system); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "likec4.config.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"name": "`+c.want+`"`) {
			t.Errorf("system %q: config %s, want name %q", c.system, raw, c.want)
		}
	}
}

// TestBoxSummary: text on a diagram box fits LikeC4's box (no mid-word cut
// by the renderer) and ends at a sentence, clause or word boundary.
func TestBoxSummary(t *testing.T) {
	short := "Repository root, file lists and change sets."
	if got := boxSummary(short); got != short {
		t.Errorf("short summary changed: %q", got)
	}
	long := "Server-rendered pages open to the LAN: GET /{$} (feed), GET /static/ (CSS), GET /avatar/{handle} (avatar image or identicon), GET /p/{id} (one post, body rendered from sanitized Markdown), GET /u/{handle} (profile and the account's posts)."
	got := boxSummary(long)
	if len(got) > boxSummaryMax || !strings.HasSuffix(got, ", …") {
		t.Errorf("long summary: %q (%d bytes)", got, len(got))
	}
	sentences := "First sentence is short. " + strings.Repeat("word ", 50)
	if got := boxSummary(sentences); got != "First sentence is short." {
		t.Errorf("first sentence: %q", got)
	}
}

func TestWriteLikeC4LeavesHandWrittenFileAlone(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.c4")
	hand := "model {\n  component hand\n}\n"
	if err := os.WriteFile(p, []byte(hand), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteLikeC4(p, "// arc:likec4:begin\n// arc:likec4:end\n", "x"); !errors.Is(err, ErrHandWritten) {
		t.Fatalf("err = %v, want ErrHandWritten", err)
	}
	if got, _ := os.ReadFile(p); string(got) != hand {
		t.Fatalf("rewritten:\n%s", got)
	}
	// An empty file is not a map anyone wrote: arc fills it.
	if err := os.WriteFile(p, []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteLikeC4(p, "// arc:likec4:begin\n// arc:likec4:end\n", "x"); err != nil {
		t.Fatalf("empty file: %v", err)
	}
}
