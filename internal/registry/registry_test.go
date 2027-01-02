package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var fixtureFiles = []string{
	"docs/readme.md",
	"internal/api/server.go",
	"internal/queue/queue.go",
	"internal/scheduler/run.go",
	"internal/store/db.go",
	"internal/workgraph/goal.go",
	"internal/workgraph/goal_test.go",
	"main.go",
}

func loadFixture(t *testing.T, name string) *Registry {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "registry", name))
	if err != nil {
		t.Fatal(err)
	}
	r, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestValidFixture(t *testing.T) {
	r := loadFixture(t, "valid.yaml")
	if ps := r.Validate(fixtureFiles); len(ps) != 0 {
		t.Fatalf("unexpected problems: %v", ps)
	}
}

func TestValidationRules(t *testing.T) {
	cases := []struct {
		fixture string
		want    []string // substrings, each must appear in some problem
	}{
		{"duplicate-ids.yaml", []string{`concepts[goal]: duplicate id "goal"`}},
		{"unknown-concept.yaml", []string{
			`flags[USE_X].concept: unknown concept "nope"`,
			`removals[old].replaced_by: unknown concept "missing"`,
		}},
		{"glob-no-match.yaml", []string{
			`concepts[goal].paths: glob "internal/nothere/**" matches no files`,
			`boundaries[b].deny: glob "internal/absent/**" matches no files`,
		}},
		{"overlap.yaml", []string{
			"concepts[internal].paths: internal/workgraph/goal.go is owned by both internal and goal (2 files overlap)",
		}},
		{"bad-date.yaml", []string{
			`flags[USE_X].expires: date "12/01/2026" is not YYYY-MM-DD`,
			`removals[old].remove_by: date "soon" is not YYYY-MM-DD`,
		}},
	}
	for _, c := range cases {
		t.Run(c.fixture, func(t *testing.T) {
			ps := loadFixture(t, c.fixture).Validate(fixtureFiles)
			var all []string
			for _, p := range ps {
				all = append(all, p.String())
			}
			joined := strings.Join(all, "\n")
			for _, w := range c.want {
				if !strings.Contains(joined, w) {
					t.Errorf("missing %q in:\n%s", w, joined)
				}
			}
		})
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "registry", "unknown-key.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(data); err == nil || !strings.Contains(err.Error(), "field path not found") {
		t.Fatalf("want unknown field error, got %v", err)
	}
}

func TestBeadsField(t *testing.T) {
	r, err := Parse([]byte("version: 1\nbeads: true\n"))
	if err != nil || !r.Beads {
		t.Fatalf("beads: true: r %+v, err %v", r, err)
	}
	if r, err := Parse([]byte("version: 1\n")); err != nil || r.Beads {
		t.Fatalf("beads must default to false: r %+v, err %v", r, err)
	}
	// Strict parse: a typo'd value is an error, not a silent false.
	if _, err := Parse([]byte("version: 1\nbeads: yes please\n")); err == nil {
		t.Fatal("non-boolean beads accepted")
	}
}

func TestRemovalPathsExemptFromExistence(t *testing.T) {
	// valid.yaml has removal path internal/gone/** that matches nothing.
	for _, p := range loadFixture(t, "valid.yaml").Validate(fixtureFiles) {
		if strings.HasPrefix(p.Entry, "removals") {
			t.Fatalf("removal paths must not need to exist: %v", p)
		}
	}
}

func TestOwnerAndIgnored(t *testing.T) {
	r := loadFixture(t, "valid.yaml")
	if c := r.Owner("internal/workgraph/goal.go"); c == nil || c.ID != "goal" {
		t.Errorf("owner = %v", c)
	}
	if c := r.Owner("main.go"); c != nil {
		t.Errorf("main.go owner = %v, want nil", c.ID)
	}
	if !r.IsIgnored("internal/workgraph/goal_test.go") || !r.IsIgnored("docs/readme.md") {
		t.Error("expected ignored")
	}
	if r.IsIgnored("main.go") {
		t.Error("main.go not ignored")
	}
}

func TestLoadMissing(t *testing.T) {
	if _, err := Load(t.TempDir()); err != ErrNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestRepoFilesWalkOutsideGit(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755)
	os.WriteFile(filepath.Join(dir, "a", "b", "c.go"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "top.go"), nil, 0o644)
	files, err := RepoFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files, ",") != "a/b/c.go,top.go" {
		t.Fatalf("files = %v", files)
	}
}

func TestBuiltinIgnore(t *testing.T) {
	r := &Registry{}
	for _, p := range []string{
		".arch/registry.yaml", "ARCHITECTURE.md", "AGENTS.md", "CLAUDE.md",
		".claude/settings.json", ".codex/hooks.json", ".opencode/plugins/arc.js",
		".agents/skills/x/SKILL.md",
	} {
		if !r.IsIgnored(p) {
			t.Errorf("%s not ignored", p)
		}
	}
	if r.IsIgnored("sub/AGENTS.md") {
		t.Error("only root AGENTS.md is built-in ignored")
	}
}

// An agent that put a concept field at the top level (round 1 of Artifactory's
// tool-value experiment: `env:` under the root) is told where the field goes.
func TestMisplacedFieldGetsHint(t *testing.T) {
	_, err := Parse([]byte("version: 1\nsystem: {name: x, summary: y}\nenv: [PORT]\n"))
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"field env not found", "concepts[].env", "edit the field there"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestUnknownFieldWithNoHomeGetsNoHint(t *testing.T) {
	_, err := Parse([]byte("version: 1\nbogus: 1\n"))
	if err == nil || strings.Contains(err.Error(), "goes under") {
		t.Fatalf("want a plain unknown-field error, got %v", err)
	}
}

// system.likec4 parses, and bad ids are validation problems (arc-3ky).
func TestLikeC4Field(t *testing.T) {
	r, err := Parse([]byte(`version: 1
system:
  name: demo
  likec4:
    extends: "games.chain-shot"
    deployment:
      - id: desktop
        nodes: [{id: pc}, {id: pc}]
      - id: desktop
        nodes: []
`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range r.Validate(nil) {
		if strings.HasPrefix(p.Entry, "system.likec4") {
			got = append(got, p.String())
		}
	}
	want := []string{
		`system.likec4.extends: "games.chain-shot" is not a dotted LikeC4 id such as host.system`,
		`system.likec4.deployment[0].nodes[1].id: duplicate node "pc"`,
		`system.likec4.deployment[1].id: duplicate environment "desktop"`,
		`system.likec4.deployment[1].nodes: an environment needs at least one node`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(got, "\n"))
	}
}

func TestKindAndTalksToValidation(t *testing.T) {
	r, err := Parse([]byte(`version: 1
system: {name: demo}
concepts:
  - {id: a, kind: weird, talks_to: [{to: a, via: x}, {to: ghost, via: x}, {to: b, via: ""}, {to: b, via: y}]}
  - {id: b, kind: entrypoint}
  - {id: c, kind: data}
  - {id: d, kind: deploy, talks_to: [{to: b, via: "HTTP /api/jobs"}]}
`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range r.Validate(nil) {
		if strings.Contains(p.Entry, ".kind") || strings.Contains(p.Entry, "talks_to") {
			got = append(got, p.String())
		}
	}
	want := []string{
		`concepts[a].kind: unknown kind "weird" (want entrypoint, data or deploy)`,
		`concepts[a].talks_to[0]: concept "a" cannot talk to itself`,
		`concepts[a].talks_to[1]: unknown concept "ghost"`,
		`concepts[a].talks_to[2]: missing via (say how: HTTP, D-Bus, cron)`,
		`concepts[a].talks_to[3]: duplicate talks_to "b"`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s", strings.Join(got, "\n"))
	}
}

// A concept's tests globs must match files, but grant no ownership: two
// concepts may list the same test file without an overlap problem.
func TestConceptTestsGlobs(t *testing.T) {
	r, err := Parse([]byte("version: 1\nconcepts:\n" +
		"  - {id: api, paths: [\"internal/api/**\"], tests: [\"internal/workgraph/goal_test.go\"]}\n" +
		"  - {id: queue, paths: [\"internal/queue/**\"], tests: [\"internal/workgraph/goal_test.go\", \"qa/**\"]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	ps := r.Validate(fixtureFiles)
	if len(ps) != 1 {
		t.Fatalf("problems = %v, want only the unmatched qa/** glob", ps)
	}
	wantProblem(t, ps, `concepts[queue].tests: glob "qa/**" matches no files`)
	if c := r.Owner("internal/workgraph/goal_test.go"); c != nil {
		t.Errorf("tests glob made %s the owner of a test file", c.ID)
	}
}

func TestConceptHubValidation(t *testing.T) {
	r, err := Parse([]byte("version: 1\nconcepts:\n" +
		"  - {id: api, paths: [\"internal/api/**\"], hub: \"shared server bootstrap\"}\n" +
		"  - {id: queue, paths: [\"internal/queue/**\"], hub: \"\"}\n" +
		"  - {id: work, paths: [\"internal/workgraph/**\"], hub: \"   \"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Concept("api").IsHub() {
		t.Error("api.IsHub() = false, want true")
	}
	if r.Concept("queue").IsHub() || r.Concept("work").IsHub() {
		t.Error("empty hub values should not report IsHub() = true")
	}
	ps := r.Validate(fixtureFiles)
	wantProblem(t, ps, "concepts[queue].hub: hub reason must not be empty")
	wantProblem(t, ps, "concepts[work].hub: hub reason must not be empty")
	if len(ps) != 2 {
		t.Fatalf("problems = %v, want 2", ps)
	}
}
