package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/Yalton/arc/internal/gitx/gittest"
)

// TestMain lets the test binary stand in for arc, so the hook 'arc init'
// installs can run it from a real git commit.
func TestMain(m *testing.M) {
	if os.Getenv("ARC_TEST_AS_BINARY") == "1" {
		main()
	}
	os.Exit(m.Run())
}

type commitRepo struct {
	t   *testing.T
	dir string
}

func (r commitRepo) try(args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput()
	return string(out), err
}

func (r commitRepo) git(args ...string) string {
	r.t.Helper()
	out, err := r.try(args...)
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func (r commitRepo) read(path string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, path))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func (r commitRepo) write(path, content string) {
	r.t.Helper()
	p := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// edit replaces old by new in path on disk.
func (r commitRepo) edit(path, old, new string) {
	r.t.Helper()
	s := r.read(path)
	if !strings.Contains(s, old) {
		r.t.Fatalf("%s has no %q:\n%s", path, old, s)
	}
	r.write(path, strings.Replace(s, old, new, 1))
}

// wantCommit checks which files the last commit holds.
func (r commitRepo) wantCommit(files ...string) {
	r.t.Helper()
	got := strings.Fields(r.git("show", "--name-only", "--format=", "HEAD"))
	if strings.Join(got, " ") != strings.Join(files, " ") {
		r.t.Errorf("commit holds %v, want %v", got, files)
	}
}

// wantCurrent checks that a clean checkout of HEAD has nothing to refresh.
func (r commitRepo) wantCurrent() {
	r.t.Helper()
	clone := filepath.Join(r.t.TempDir(), "clone")
	r.git("clone", "-q", r.dir, clone)
	r.t.Chdir(clone)
	if code, _, errOut := runArc("sync", "--push=false"); code != exitOK {
		r.t.Fatalf("sync: %d %s", code, errOut)
	}
	if d, _ := (commitRepo{r.t, clone}).try("diff", "--stat"); d != "" {
		r.t.Errorf("the commit holds an old generated file:\n%s", d)
	}
	r.t.Chdir(r.dir)
}

const (
	archMD = "ARCHITECTURE.md"
	mapC4  = "architecture/demo.c4"
	regYML = ".arch/registry.yaml"
)

// newCommitRepo is an enrolled repository with arc's pre-commit hook, a
// generated map and hand-written text around both generated blocks.
func newCommitRepo(t *testing.T) commitRepo {
	t.Helper()
	bin := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "arc"), []byte("#!/bin/sh\nARC_TEST_AS_BINARY=1 exec '"+self+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_SERVER_URL", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	r := commitRepo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.name", "test")
	r.git("config", "user.email", "test@example.com")
	r.write(regYML, `version: 1
system: {name: demo, summary: First summary.}
ignore: [".arch/**", "*.md", "architecture/**"]
concepts:
  - {id: cli, summary: Entry., reason: R., paths: ["cli/**"]}
  - {id: core, summary: Core., reason: R., paths: ["core/**"]}
  - {id: util, summary: Util., reason: R., paths: ["util/**"]}
`)
	r.write("cli/m.py", "import core.c\n")
	r.write("core/c.py", "X = 1\n")
	r.write("util/u.py", "Y = 1\n")
	t.Chdir(r.dir)
	for _, args := range [][]string{{"sync", "--push=false"}, {"init", "--no-detect"}} {
		if code, _, errOut := runArc(args...); code != exitOK {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
	}
	r.write(archMD, "# Design\n\nTop line.\n\n"+r.read(archMD)+"\nBottom line.\n")
	r.write(mapC4, r.read(mapC4)+"\n// my note\n")
	r.git("add", "-A")
	r.git("commit", "-qm", "base")
	r.wantCurrent()
	return r
}

// A registry edit committed without 'arc render' carries the new copy.
func TestCommitRefreshesGeneratedFiles(t *testing.T) {
	r := newCommitRepo(t)
	r.edit(regYML, "First summary", "Second summary")
	r.git("add", regYML)
	r.git("commit", "-qm", "x")
	r.wantCommit(regYML, archMD, mapC4)
	r.wantCurrent()
	if s := r.git("status", "--porcelain"); s != "" {
		t.Errorf("working tree not clean:\n%s", s)
	}
}

// Only the staged half of each file counts, and unstaged work next to it
// stays out of the commit and on disk.
func TestCommitRefreshIgnoresUnstagedWork(t *testing.T) {
	r := newCommitRepo(t)
	r.edit(regYML, "First summary", "Second summary")
	r.write("cli/m.py", "import core.c\nimport util.u\n")
	r.git("add", regYML, "cli/m.py")
	r.edit(regYML, "Core.", "Unstaged core.")
	r.write("core/c.py", "import util.u\n")
	r.edit(archMD, "Bottom line.", "Unstaged prose.")
	r.edit(mapC4, "// my note", "// unstaged note")
	r.write("notes.md", "untracked\n")
	r.git("commit", "-qm", "x")
	r.wantCommit(regYML, archMD, mapC4, "cli/m.py")
	if md := r.git("show", "HEAD:"+archMD); !strings.Contains(md, "Second summary") || !strings.Contains(md, "Bottom line.") {
		t.Errorf("committed %s:\n%s", archMD, md)
	}
	c4 := r.git("show", "HEAD:"+mapC4)
	if !strings.Contains(c4, "demo.cli -[uses]-> demo.util") || strings.Contains(c4, "demo.core -[uses]-> demo.util") || !strings.Contains(c4, "// my note") {
		t.Errorf("committed map is not that of the staged code:\n%s", c4)
	}
	if got := r.read(archMD); !strings.Contains(got, "Unstaged prose.") || !strings.Contains(got, "Second summary") {
		t.Errorf("working copy:\n%s", got)
	}
	if got := r.read(mapC4); !strings.Contains(got, "// unstaged note") || !strings.Contains(got, "demo.cli -[uses]-> demo.util") {
		t.Errorf("working copy:\n%s", got)
	}
	want := " M " + regYML + "\n M " + archMD + "\n M " + mapC4 + "\n M core/c.py\n?? notes.md\n"
	if s := r.git("status", "--porcelain"); s != want {
		t.Errorf("status after the commit:\n%s", s)
	}
}

// A block the user already rendered from unstaged registry edits stays on
// disk; the commit still gets the block of the staged registry.
func TestCommitRefreshKeepsNewerRender(t *testing.T) {
	r := newCommitRepo(t)
	r.edit(regYML, "First summary", "Second summary")
	r.git("add", regYML)
	r.edit(regYML, "Second summary", "Third summary")
	if code, _, errOut := runArc("render"); code != exitOK {
		t.Fatal(errOut)
	}
	r.git("commit", "-qm", "x")
	if got := r.git("show", "HEAD:"+archMD); !strings.Contains(got, "Second summary") {
		t.Errorf("committed:\n%s", got)
	}
	if got := r.read(archMD); !strings.Contains(got, "Third summary") {
		t.Errorf("working copy lost the newer render:\n%s", got)
	}
}

// git gives 'commit -a' and 'commit <path>' an index of their own, and a
// linked worktree keeps its index elsewhere.
func TestCommitRefreshOtherIndexes(t *testing.T) {
	for name, args := range map[string][]string{"all": {"-a"}, "path": {"--", regYML}} {
		t.Run(name, func(t *testing.T) {
			r := newCommitRepo(t)
			wt := filepath.Join(t.TempDir(), "wt")
			r.git("worktree", "add", "-q", wt)
			r.dir, r.t = wt, t
			t.Chdir(wt)
			r.edit(regYML, "First summary", "Second summary")
			r.git(append([]string{"commit", "-qm", "x"}, args...)...)
			r.wantCommit(regYML, archMD, mapC4)
			r.wantCurrent()
			// 'commit <path>' leaves the normal index behind; the next
			// commit brings it back in step.
			r.write("notes.md", "n\n")
			r.git("add", "notes.md")
			r.git("commit", "-qm", "y")
			r.wantCommit("notes.md")
			if s := r.git("status", "--porcelain"); s != "" {
				t.Errorf("status:\n%s", s)
			}
		})
	}
}

// Files that got old without the hook are repaired by the next commit,
// whatever it changes; a commit that changes nothing stays empty.
func TestNextCommitRepairsOldFiles(t *testing.T) {
	r := newCommitRepo(t)
	r.edit(regYML, "First summary", "Second summary")
	r.git("-c", "core.hooksPath=/dev/null", "commit", "-qam", "web edit")
	if code, out, errOut := runArc("gate", "--base", "HEAD~1"); code != exitOK {
		t.Fatalf("the pull-request gate failed on an old generated file:\n%s%s", out, errOut)
	}
	r.git("commit", "-q", "--allow-empty", "-m", "empty")
	r.wantCommit()
	r.write("notes.md", "n\n")
	r.git("add", "notes.md")
	r.git("commit", "-qm", "x")
	r.wantCommit(archMD, mapC4, "notes.md")
	r.wantCurrent()
}

// arc writes only its own blocks: files without markers and untracked files
// are left alone, and a staged registry that cannot be read still blocks.
func TestCommitRefreshLimits(t *testing.T) {
	r := newCommitRepo(t)
	r.git("rm", "-q", "--cached", mapC4)
	r.write(archMD, "# By hand\n")
	r.edit(regYML, "First summary", "Second summary")
	r.git("add", regYML, archMD)
	r.git("commit", "-qm", "x")
	r.wantCommit(regYML, archMD, mapC4)
	if got := r.git("show", "HEAD:"+archMD); got != "# By hand\n" {
		t.Errorf("hand-written file changed:\n%s", got)
	}
	if got := r.read(mapC4); strings.Contains(got, "Second summary") {
		t.Errorf("untracked map changed:\n%s", got)
	}

	r.edit(regYML, "version: 1", "version: [")
	r.git("add", regYML)
	r.edit(regYML, "version: [", "version: 1") // fine on disk, broken in the index
	if out, err := r.try("commit", "-qm", "x"); err == nil || !strings.Contains(out, "staged "+regYML) {
		t.Errorf("a broken staged registry was committed: %v\n%s", err, out)
	}

	// An invalid registry is refused before its view is written anywhere.
	r = newCommitRepo(t)
	before := r.read(archMD)
	r.edit(regYML, "First summary", "Second summary")
	r.edit(regYML, "version: 1", "version: 9")
	r.git("add", regYML)
	if out, err := r.try("commit", "-qm", "x"); err == nil || !strings.Contains(out, "[registry]") {
		t.Errorf("an invalid registry was committed: %v\n%s", err, out)
	}
	if got := r.read(archMD); got != before {
		t.Errorf("view of an invalid registry was written:\n%s", got)
	}
}

// arc-i29: whatever a refresh leaves old is named on stderr.
func TestCommitNamesWhatItLeavesOld(t *testing.T) {
	r := newCommitRepo(t)
	r.edit(regYML, "First summary.", "Second summary.")
	out, err := r.try("commit", "-m", "named path", regYML)
	if err != nil || !strings.Contains(out, "run: git add "+archMD) {
		t.Errorf("git commit <path>: %v\n%s", err, out)
	}

	r = newCommitRepo(t)
	r.edit(regYML, "First summary.", "Second summary.")
	r.git("add", regYML)
	r.write(archMD, strings.ReplaceAll(r.read(archMD), "\n", "\r\n"))
	if out, err = r.try("commit", "-m", "line ends"); err != nil || !strings.Contains(out, archMD+": the working copy keeps its own generated block") {
		t.Errorf("working copy with CRLF: %v\n%s", err, out)
	}

	// The staged registry names a folder that only exists untracked.
	r = newCommitRepo(t)
	r.edit(regYML, "  - {id: util,", "  - {id: later, summary: Later., reason: R., paths: [\"later/**\"]}\n  - {id: util,")
	r.write("later/l.py", "Z = 1\n")
	r.git("add", regYML)
	if out, _ = r.try("commit", "-m", "untracked"); !strings.Contains(out, "generated files not refreshed") {
		t.Errorf("registry ahead of the tracked files:\n%s", out)
	}
}

func TestSyncStageSaysItDidNothing(t *testing.T) {
	newCommitRepo(t)
	if code, _, errOut := runArc("sync", "--stage"); code != exitOK || !strings.Contains(errOut, "nothing done") {
		t.Errorf("code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runArc("sync", "--stage", "--quiet"); code != exitOK || errOut != "" {
		t.Errorf("--quiet: code %d, stderr %q", code, errOut)
	}
}
