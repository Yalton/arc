package hook

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/Yalton/arc/internal/gitx/gittest"
)

var now = time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)

const testRegistry = `version: 1
system: {name: demo, summary: Demo.}
ignore: ["**/*_test.go"]
concepts:
  - id: goal
    name: Goal
    summary: Operator goals.
    paths: ["internal/goal/**"]
    rules: [Goals are work nodes.]
`

// newRepo creates a git repo with a registry and one owned file.
func newRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, ".arch/registry.yaml", testRegistry)
	write(t, root, "internal/goal/goal.go", "package goal\n")
	write(t, root, "legacy/old.go", "package legacy\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "init")
	// Resolve symlinks (e.g. /tmp on macOS) so paths match git's top-level.
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// git runs git in root with no user or system config.
func git(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func pre(root, session string, paths ...string) Event {
	return Event{Kind: PreWrite, SessionID: session, Cwd: root, Paths: paths}
}

func TestDecideUnownedNewFileDenied(t *testing.T) {
	root := newRepo(t)
	d := Decide(pre(root, "s1", "internal/foo/x.go"), now)
	if !d.Deny || !strings.Contains(d.Reason, "internal/foo/x.go: unowned") {
		t.Fatalf("got %+v", d)
	}
}

func TestDecideUnownedExistingFileAllowed(t *testing.T) {
	root := newRepo(t)
	if d := Decide(pre(root, "s1", filepath.Join(root, "legacy/old.go")), now); d.Deny || d.Warning != "" {
		t.Fatalf("editing a pre-existing unowned file must be allowed: %+v", d)
	}
}

func TestDecideOwnedContextOncePerSession(t *testing.T) {
	root := newRepo(t)
	d := Decide(pre(root, "s1", "internal/goal/new.go"), now)
	if d.Deny || !strings.Contains(d.Context, "Goals are work nodes.") {
		t.Fatalf("first: %+v", d)
	}
	if d := Decide(pre(root, "s1", "internal/goal/goal.go"), now); d.Context != "" || d.Deny {
		t.Fatalf("second in same session must have no context: %+v", d)
	}
	if d := Decide(pre(root, "s2", "internal/goal/goal.go"), now); d.Context == "" {
		t.Fatal("new session must get context again")
	}
}

func TestDecideNewFileRepeatsProvides(t *testing.T) {
	root := newRepo(t)
	write(t, root, "internal/goal/goal.go", "package goal\n\n// NewGoal makes a goal.\nfunc NewGoal() {}\n")
	d := Decide(pre(root, "s1", "internal/goal/goal.go"), now)
	if !strings.Contains(d.Context, "Goals are work nodes.") || !strings.Contains(d.Context, "internal/goal/goal.go: NewGoal") {
		t.Fatalf("first brief must list provides: %+v", d)
	}
	// Briefed already: editing an existing file adds nothing...
	if d := Decide(pre(root, "s1", "internal/goal/goal.go"), now); d.Context != "" {
		t.Fatalf("edit: %+v", d)
	}
	// ...but creating a file repeats what the concept provides, without
	// the rest of the brief.
	d = Decide(pre(root, "s1", "internal/goal/other.go"), now)
	if !strings.Contains(d.Context, "creating a new file") || !strings.Contains(d.Context, "NewGoal") ||
		strings.Contains(d.Context, "Goals are work nodes.") {
		t.Fatalf("new file: %+v", d)
	}
}

func TestDecideIgnoredAndOutside(t *testing.T) {
	root := newRepo(t)
	if d := Decide(pre(root, "s1", "internal/foo/x_test.go"), now); d != (Decision{}) {
		t.Fatalf("ignored: %+v", d)
	}
	if d := Decide(pre(root, "s1", "/nonexistent-arc-dir/x.go"), now); d != (Decision{}) {
		t.Fatalf("outside: %+v", d)
	}
}

func TestDecideNoRegistryAllows(t *testing.T) {
	root := newRepo(t)
	os.Remove(filepath.Join(root, ".arch/registry.yaml"))
	if d := Decide(pre(root, "s1", "new/x.go"), now); d != (Decision{}) {
		t.Fatalf("got %+v", d)
	}
}

func TestDecideBrokenRegistryWarnsAndAllows(t *testing.T) {
	root := newRepo(t)
	write(t, root, ".arch/registry.yaml", "version: [")
	d := Decide(pre(root, "s1", "new/x.go"), now)
	if d.Deny || d.Warning == "" {
		t.Fatalf("got %+v", d)
	}
}

func TestBdCreateDir(t *testing.T) {
	for cmd, want := range map[string]bool{
		`bd create "x" -p 1`:                    true,
		`bd q "x"`:                              true,
		`bd -C /other create "x"`:               true,
		`bd --db /tmp/x --quiet create "x"`:     true,
		`cd /other && bd create --title=x`:      true,
		"make\nbd create x":                     true,
		`true;bd create x`:                      true,
		`echo x | bd create --stdin`:            true,
		`BD_ACTOR=me bd create x`:               true,
		`(bd create x)`:                         true,
		`bd create "x" --json | jq -r .id`:      true,
		`bd create "x" | tail -n 1`:             true,
		`ID=$(bd create "x" --silent)`:          true,
		`for t in a b; do bd create "$t"; done`: true,
		`echo bd created`:                       false,
		`abd create`:                            false,
		`bd list`:                               false,
		`bd show x`:                             false,
		`git status`:                            false,
	} {
		if _, got := bdCreateDir(cmd, "/repo"); got != want {
			t.Errorf("%q: got %v want %v", cmd, got, want)
		}
	}
	if dir, ok := bdCreateDir("cd /other && bd create x", "/repo"); !ok || dir != "/other" {
		t.Fatalf("cd target: got %q %v", dir, ok)
	}
	if dir, ok := bdCreateDir("bd -C /other create x", "/repo"); !ok || dir != "/other" {
		t.Fatalf("-C target: got %q %v", dir, ok)
	}
	if dir, ok := bdCreateDir("bd -C=sub create x", "/repo"); !ok || dir != "/repo/sub" {
		t.Fatalf("-C= relative target: got %q %v", dir, ok)
	}
}

// fakeBd puts testdata/fakebd first on PATH and returns its state dir.
func fakeBd(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "testdata", "fakebd"))
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	t.Setenv("FAKEBD_DIR", state)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return state
}

func fakeRecentBead(t *testing.T, state, id, title, desc string) {
	t.Helper()
	recent := now.Add(-30 * time.Second).Format(time.RFC3339)
	data, _ := json.Marshal([]map[string]any{{"id": id, "title": title, "description": desc, "status": "open", "created_at": recent}})
	write(t, state, "list.json", string(data))
}

func readFake(t *testing.T, state, name string) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(state, name))
	return string(data)
}

func post(root, command, output string) Event {
	return Event{Kind: PostShell, SessionID: "s1", Cwd: root, Command: command, Output: output}
}

func TestPostShellTriagesRecentUntriagedBeads(t *testing.T) {
	root := newRepo(t)
	state := fakeBd(t)
	recent := now.Add(-30 * time.Second).Format(time.RFC3339)
	old := now.Add(-5 * time.Minute).Format(time.RFC3339)
	write(t, state, "list.json", `[
		{"id": "a-new", "title": "New", "description": "Concepts touched: goal", "status": "open", "created_at": "`+recent+`"},
		{"id": "a-claimed", "title": "Claimed", "description": "Concepts touched: goal", "status": "in_progress", "created_at": "`+recent+`"},
		{"id": "a-closed", "title": "Closed", "description": "Concepts touched: goal", "status": "closed", "created_at": "`+recent+`"},
		{"id": "a-done", "title": "Done", "description": "Concepts touched: goal", "notes": "--- arc triage ---\n--- end arc triage ---", "status": "open", "created_at": "`+recent+`"},
		{"id": "a-old", "title": "Old", "description": "Concepts touched: goal", "status": "open", "created_at": "`+old+`"}
	]`)
	// Works even when output has no bead id, and catches claimed (in_progress) beads.
	d := Decide(post(root, `ID=$(bd create "New" --silent) && bd update "$ID" --claim`, ""), now)
	if d.Deny || !strings.Contains(d.Context, "a-new: missing template field") ||
		!strings.Contains(d.Context, "a-claimed: missing template field") ||
		strings.Contains(d.Context, "a-closed") || strings.Contains(d.Context, "a-done") || strings.Contains(d.Context, "a-old") {
		t.Fatalf("got %+v", d)
	}
	// A commit message containing "bd create" does no harm when no untriaged recent beads exist.
	write(t, state, "list.json", `[{"id": "a-done", "title": "Done", "notes": "--- arc triage ---\n--- end arc triage ---", "status": "open", "created_at": "`+recent+`"}]`)
	if d := Decide(post(root, `git commit -m "bd create x"`, ""), now); d != (Decision{}) {
		t.Fatalf("commit message must do no harm: %+v", d)
	}
}

func TestPostShellCdIntoOtherRepo(t *testing.T) {
	repoA := newRepo(t)
	repoB := newRepo(t)
	state := fakeBd(t)
	fakeRecentBead(t, state, "b-1", "New in B", "Concepts touched: goal")
	d := Decide(post(repoA, "cd "+repoB+" && bd create 'New in B' | tail -n 1", ""), now)
	if d.Deny || !strings.Contains(d.Context, "b-1: missing template field") {
		t.Fatalf("got %+v", d)
	}
}

func TestPostShellNeverBlocks(t *testing.T) {
	root := newRepo(t)
	state := fakeBd(t)
	// Not a bd create: bd is not consulted.
	if d := Decide(post(root, "bd list", ""), now); d != (Decision{}) || readFake(t, state, "calls") != "" {
		t.Fatalf("got %+v", d)
	}
	// Update failure: warning only.
	fakeRecentBead(t, state, "a-404", "X", "Concepts touched: goal")
	write(t, state, "fail-update-a-404", "locked\n")
	d := Decide(post(root, "bd create x", ""), now)
	if d.Deny || d.Context != "" || !strings.Contains(d.Warning, "a-404") {
		t.Fatalf("got %+v", d)
	}
	// No beads workspace: notice as a warning.
	write(t, state, "nows", "")
	if d := Decide(post(root, "bd create x", ""), now); d.Deny || d.Context != "" || !strings.Contains(d.Warning, "bead features skipped") {
		t.Fatalf("got %+v", d)
	}
	// No registry: silent.
	os.Remove(filepath.Join(root, ".arch/registry.yaml"))
	if d := Decide(post(root, "bd create x", ""), now); d != (Decision{}) {
		t.Fatalf("got %+v", d)
	}
}

const moduleRegistry = `version: 1
system: {name: demo, summary: Demo.}
concepts:
  - id: app
    name: App
    summary: The program.
    paths: ["**"]
modules:
  - id: Kit
    summary: A kit.
    paths: ["addons/Kit/**"]
    entry: [Kit.Run]
    rules: [Configure it through its autoload.]
  - id: lib
    summary: Vendored lib.
    paths: ["vendor/lib/**"]
    import: example.com/lib
`

// moduleRepo builds a repo with a catch-all concept, module Kit as a real
// submodule at addons/Kit and a vendored module lib.
func moduleRepo(t *testing.T) string {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "kit.git")
	seed := t.TempDir()
	git(t, seed, "init", "-q")
	write(t, seed, "a.cs", "class A {}\n")
	git(t, seed, "add", "-A")
	git(t, seed, "commit", "-q", "-m", "kit")
	git(t, filepath.Dir(bare), "clone", "-q", "--bare", seed, bare)

	root := t.TempDir()
	git(t, root, "init", "-q")
	write(t, root, ".arch/registry.yaml", moduleRegistry)
	write(t, root, "vendor/lib/x.go", "package lib\n")
	write(t, root, "main.go", "package main\n")
	git(t, root, "add", "-A")
	git(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", bare, "addons/Kit")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "init")
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestModulePreWriteDenied(t *testing.T) {
	root := moduleRepo(t)
	d := Decide(pre(root, "s1", "addons/Kit/a.cs"), now)
	want := "addons/Kit/a.cs is inside installed module Kit; do not edit it. Configure it through its autoload. Use its public surface: Kit.Run."
	if !d.Deny || d.Reason != want {
		t.Fatalf("got %+v", d)
	}
	d = Decide(pre(root, "s1", "vendor/lib/x.go"), now)
	if !d.Deny || !strings.HasPrefix(d.Reason, "vendor/lib/x.go is inside installed module lib; do not edit it.") ||
		!strings.Contains(d.Reason, "Use its public surface: import example.com/lib.") {
		t.Fatalf("got %+v", d)
	}
	// New file in a not yet existing directory under a module.
	if d := Decide(pre(root, "s1", "vendor/lib/new/dir/y.go"), now); !d.Deny {
		t.Fatalf("new dir: %+v", d)
	}
}

func TestModuleInstalledLineOncePerSession(t *testing.T) {
	root := moduleRepo(t)
	const line = "Installed modules (use, never edit): Kit, lib"
	d := Decide(pre(root, "s1", "Player.cs"), now)
	if d.Deny || !strings.Contains(d.Context, line) {
		t.Fatalf("first: %+v", d)
	}
	if d := Decide(pre(root, "s1", "Other.cs"), now); d.Deny || strings.Contains(d.Context, line) {
		t.Fatalf("second: %+v", d)
	}
	if d := Decide(pre(root, "s2", "Player.cs"), now); !strings.Contains(d.Context, line) {
		t.Fatalf("new session: %+v", d)
	}
}

func TestModuleWriteFromInsideSubmodule(t *testing.T) {
	root := moduleRepo(t)
	kit := filepath.Join(root, "addons/Kit")
	d := Decide(Event{Kind: PreWrite, SessionID: "s1", Cwd: kit, Paths: []string{"a.cs"}}, now)
	if !d.Deny || !strings.HasPrefix(d.Reason, "addons/Kit/a.cs is inside installed module Kit") {
		t.Fatalf("got %+v", d)
	}
	d = Decide(Event{Kind: PreWrite, SessionID: "s1", Cwd: kit, Paths: []string{"newdir/b.cs"}}, now)
	if !d.Deny || !strings.HasPrefix(d.Reason, "addons/Kit/newdir/b.cs is inside") {
		t.Fatalf("new dir: %+v", d)
	}
}

func TestModuleOwnRegistrySubmoduleKeepsOwn(t *testing.T) {
	// A submodule with its own registry, inside a superproject with none.
	bare := filepath.Join(t.TempDir(), "inner.git")
	seed := t.TempDir()
	git(t, seed, "init", "-q")
	write(t, seed, ".arch/registry.yaml", moduleRegistry)
	write(t, seed, "vendor/lib/x.go", "package lib\n")
	git(t, seed, "add", "-A")
	git(t, seed, "commit", "-q", "-m", "inner")
	git(t, filepath.Dir(bare), "clone", "-q", "--bare", seed, bare)
	super := t.TempDir()
	git(t, super, "init", "-q")
	git(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", bare, "inner")
	inner := filepath.Join(super, "inner")
	if d := Decide(Event{Kind: PreWrite, SessionID: "s", Cwd: inner, Paths: []string{"vendor/lib/x.go"}}, now); !d.Deny ||
		!strings.HasPrefix(d.Reason, "vendor/lib/x.go is inside installed module lib") {
		t.Fatalf("got %+v", d)
	}
	// And a superproject with a registry does not override an inner one.
	write(t, super, ".arch/registry.yaml", testRegistry)
	if d := Decide(Event{Kind: PreWrite, SessionID: "s", Cwd: inner, Paths: []string{"vendor/lib/x.go"}}, now); !d.Deny ||
		!strings.Contains(d.Reason, "installed module lib") {
		t.Fatalf("inner registry must win: %+v", d)
	}
}

// The review's repro: a plain submodule (not a module) inside a project
// with a registry is not judged by the project's registry, as before
// modules existed: the superproject tracks only its gitlink.
func TestPlainSubmoduleNotJudgedBySuperproject(t *testing.T) {
	bare := filepath.Join(t.TempDir(), "lib.git")
	seed := t.TempDir()
	git(t, seed, "init", "-q")
	write(t, seed, "lib.c", "int x;\n")
	git(t, seed, "add", "-A")
	git(t, seed, "commit", "-q", "-m", "lib")
	git(t, filepath.Dir(bare), "clone", "-q", "--bare", seed, bare)
	super := newRepo(t) // concept internal/goal/** only
	git(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", bare, "third/lib")
	git(t, super, "commit", "-q", "-m", "lib")
	if d := Decide(pre(super, "s", "third/lib/new.c"), now); d != (Decision{}) {
		t.Fatalf("write from the superproject: %+v", d)
	}
	lib := filepath.Join(super, "third/lib")
	if d := Decide(Event{Kind: PreWrite, SessionID: "s", Cwd: lib, Paths: []string{"new/dir/x.c"}}, now); d != (Decision{}) {
		t.Fatalf("write from inside: %+v", d)
	}
	write(t, super, "third/lib/made.c", "int y;\n")
	if d := Decide(shell(lib, "s"), now); d != (Decision{}) {
		t.Fatalf("shell inside: %+v", d)
	}
	// A module under the same superproject still resolves to it.
	write(t, super, ".arch/registry.yaml", testRegistry+"modules:\n  - {id: lib, summary: L., paths: [\"third/lib/**\"], entry: [lib_init]}\n")
	if d := Decide(pre(super, "s", "third/lib/new.c"), now); !d.Deny || !strings.HasPrefix(d.Reason, "third/lib/new.c is inside installed module lib") {
		t.Fatalf("module: %+v", d)
	}
}

// A submodule whose .git is a directory (cloned in place, or its git dir
// moved back) still belongs to the superproject's registry.
func TestModuleWriteFromSubmoduleWithGitDir(t *testing.T) {
	root := moduleRepo(t)
	kit := filepath.Join(root, "addons/Kit")
	gitdir := filepath.Join(root, ".git/modules/addons/Kit")
	if err := os.Remove(filepath.Join(kit, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(gitdir, filepath.Join(kit, ".git")); err != nil {
		t.Fatal(err)
	}
	git(t, root, "config", "--file", filepath.Join(kit, ".git/config"), "--unset", "core.worktree")
	d := Decide(Event{Kind: PreWrite, SessionID: "s1", Cwd: kit, Paths: []string{"a.cs"}}, now)
	if !d.Deny || !strings.HasPrefix(d.Reason, "addons/Kit/a.cs is inside installed module Kit") {
		t.Fatalf("got %+v", d)
	}
}
