package initcmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	_ "github.com/Yalton/arc/internal/gitx/gittest"
	"github.com/Yalton/arc/internal/registry"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepo makes a git repository with the given files committed.
func newRepo(t *testing.T, files ...string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	root := filepath.Join(t.TempDir(), "myrepo")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q")
	for _, f := range files {
		write(t, root, f, "x\n")
	}
	if len(files) > 0 {
		git(t, root, "add", "-A")
		git(t, root, "commit", "-q", "-m", "init")
	}
	return root
}

// snapshot reads every regular file under root except .git internals other
// than hooks, keyed by relative path, with mode bits.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() && rel == ".git" {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fi, _ := d.Info()
			out[rel] = fi.Mode().String() + "\n" + string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	hooks, _ := filepath.Glob(filepath.Join(root, ".git", "hooks", "pre-commit*"))
	for _, h := range hooks {
		data, _ := os.ReadFile(h)
		fi, _ := os.Stat(h)
		rel, _ := filepath.Rel(root, h)
		out[rel] = fi.Mode().String() + "\n" + string(data)
	}
	return out
}

func validate(t *testing.T, root string) *registry.Registry {
	t.Helper()
	reg, err := registry.Load(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	files, err := registry.RepoFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if ps := reg.Validate(files); len(ps) > 0 {
		t.Fatalf("validate: %v", ps)
	}
	return reg
}

func TestFreshInit(t *testing.T) {
	root := newRepo(t, "main.go", "internal/a/a.go")
	res, err := Run(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{registry.Path, gitignorePath, "ARCHITECTURE.md", "AGENTS.md", ".git/hooks/pre-commit"}
	if !reflect.DeepEqual(res.Created, want) {
		t.Errorf("created = %v, want %v", res.Created, want)
	}
	if len(res.Updated) != 0 {
		t.Errorf("updated = %v", res.Updated)
	}
	reg := validate(t, root)
	if reg.System.Name != "myrepo" || reg.Limits.FileLines != 1000 || reg.Limits.FunctionLines != 150 || len(reg.Concepts) != 0 {
		t.Errorf("unexpected registry: %+v", reg)
	}
	if !reg.IsIgnored("internal/a/a_test.go") || !reg.IsIgnored("web/x.spec.ts") || !reg.IsIgnored("pkg/test_x.py") {
		t.Error("default ignores missing test patterns")
	}
	gi, _ := os.ReadFile(filepath.Join(root, ".arch", ".gitignore"))
	if string(gi) != "cache/\n" {
		t.Errorf(".arch/.gitignore = %q", gi)
	}
	for _, f := range []string{"ARCHITECTURE.md", "AGENTS.md"} {
		data, _ := os.ReadFile(filepath.Join(root, f))
		if !strings.Contains(string(data), registry.BeginMarker) {
			t.Errorf("%s has no arc block", f)
		}
	}
	fi, err := os.Stat(filepath.Join(root, ".git", "hooks", "pre-commit"))
	if err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("hook not installed executable: %v %v", fi, err)
	}
	if changed, _ := reg.Render(root); len(changed) != 0 {
		t.Errorf("render after init changed %v", changed)
	}
}

func TestRerunIdempotent(t *testing.T) {
	root := newRepo(t, "internal/a/a.go", "cmd/arc/main.go")
	write(t, root, "CLAUDE.md", "# Claude\n")
	if _, err := Run(root, Options{Scan: true}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, root)
	res, err := Run(root, Options{Scan: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Created)+len(res.Updated) != 0 {
		t.Errorf("rerun changed: created %v updated %v", res.Created, res.Updated)
	}
	if !reflect.DeepEqual(before, snapshot(t, root)) {
		t.Error("rerun changed file bytes")
	}
	joined := strings.Join(res.Notices, "\n")
	if !strings.Contains(joined, "left unchanged") || !strings.Contains(joined, "--scan ignored") {
		t.Errorf("notices = %v", res.Notices)
	}
}

func TestNeverOverwritesRegistry(t *testing.T) {
	root := newRepo(t, "internal/a/a.go")
	custom := "version: 1\nsystem:\n  name: custom\n  summary: mine\n"
	write(t, root, registry.Path, custom)
	res, err := Run(root, Options{Scan: true})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, registry.Path))
	if string(got) != custom {
		t.Errorf("registry overwritten:\n%s", got)
	}
	for _, c := range res.Created {
		if c == registry.Path {
			t.Error("registry reported created")
		}
	}
	arch, _ := os.ReadFile(filepath.Join(root, "ARCHITECTURE.md"))
	if !strings.Contains(string(arch), "custom") {
		t.Error("render did not use existing registry")
	}
}

func TestScan(t *testing.T) {
	root := newRepo(t,
		"main.go", "Makefile", "README.md",
		"internal/x.go",
		"internal/a/a.go", "internal/a/a_test.go",
		"internal/b/sub/b.go",
		"internal/arc/arc.go",
		"internal/onlytests/x_test.go",
		"internal/.hidden/h.go",
		"cmd/arc/main.go",
		"web/app.js", "web/app.test.js",
		"docs/guide.txt",
		".hidden/x.go",
		"testdata/fixture.go",
		"pkg/util/u.go",
	)
	res, err := Run(root, Options{Scan: true})
	if err != nil {
		t.Fatal(err)
	}
	reg := validate(t, root)
	var got []string
	for _, c := range reg.Concepts {
		if !c.Draft || c.Summary != "TODO" || len(c.Paths) != 1 {
			t.Errorf("bad draft %+v", c)
		}
		got = append(got, c.ID+" "+c.Name+" "+c.Paths[0])
	}
	want := []string{
		"cmd-arc Cmd Arc cmd/arc/**",
		"internal Internal internal/*",
		"a A internal/a/**",
		"internal-arc Internal Arc internal/arc/**",
		"b B internal/b/**",
		"util Util pkg/util/**",
		"web Web web/**",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("concepts:\n got %q\nwant %q", got, want)
	}
	if !strings.Contains(strings.Join(res.Notices, "\n"), "left 1 root-level file(s) unowned") {
		t.Errorf("notices = %v", res.Notices)
	}
}

func TestScanOutsideGit(t *testing.T) {
	root := t.TempDir()
	write(t, root, "src/core/c.py", "x\n")
	res, err := Run(root, Options{Scan: true})
	if err != nil {
		t.Fatal(err)
	}
	reg := validate(t, root)
	if len(reg.Concepts) != 1 || reg.Concepts[0].ID != "core" {
		t.Errorf("concepts = %+v", reg.Concepts)
	}
	if !strings.Contains(strings.Join(res.Notices, "\n"), "not a git repository") {
		t.Errorf("notices = %v", res.Notices)
	}
}

func TestSkeletonParsesWithDrafts(t *testing.T) {
	text := skeleton(`we"ird`, []draft{{id: "a", name: "A", paths: []string{"a/**"}}}, nil, false)
	reg, err := registry.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if reg.System.Name != `we"ird` || len(reg.Concepts) != 1 || !reg.Concepts[0].Draft {
		t.Errorf("%+v", reg)
	}
}

// TestSkeletonIsShort guards arc-yhi: a fresh registry holds only what a new
// repository needs, with the ignore defaults built in.
func TestSkeletonIsShort(t *testing.T) {
	text := skeleton("demo", nil, nil, false)
	if n := strings.Count(text, "\n"); n > 40 {
		t.Errorf("skeleton has %d lines, want at most 40:\n%s", n, text)
	}
	reg, err := registry.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if !reg.IgnoreDefaults || !reg.IsIgnored("docs/x.txt") || reg.Limits.FileLines != 1000 || reg.Limits.FunctionLines != 150 {
		t.Errorf("%+v", reg)
	}
}

func TestSystemNameInLinkedWorktree(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	root := filepath.Join(t.TempDir(), "myproj")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q")
	write(t, root, "main.go", "x\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "init")
	wt := filepath.Join(root, ".worktrees", "feature")
	git(t, root, "worktree", "add", "-q", wt, "-b", "feature")
	if _, err := Run(wt, Options{}); err != nil {
		t.Fatal(err)
	}
	reg, err := registry.Load(wt)
	if err != nil {
		t.Fatal(err)
	}
	if reg.System.Name != "myproj" {
		t.Errorf("system name = %q, want myproj", reg.System.Name)
	}
}

func TestDefaultIgnoreCoversNestedLockfiles(t *testing.T) {
	for _, f := range []string{"package-lock.json", "web/package-lock.json", "a/b/pnpm-lock.yaml",
		"web/yarn.lock", "svc/Cargo.lock", "go.sum", "tools/go.sum", "py/poetry.lock", "py/uv.lock",
		"static/htmx.min.js", "static/site.min.css"} {
		if !matchAny(registry.DefaultIgnore, f) {
			t.Errorf("default ignore must cover %s", f)
		}
	}
}

// TestScanMarksScripts guards arc-jt6: a draft holding a script run
// directly without a shebang is proposed as kind: entrypoint; one whose
// script has a shebang, or that holds library code, is not.
func TestScanMarksScripts(t *testing.T) {
	root := newRepo(t)
	write(t, root, "jobs/sync.py", "import os\n\ndef run():\n    pass\n\nif __name__ == \"__main__\":\n    run()\n")
	write(t, root, "jobs/util.py", "def f():\n    return 1\n")
	write(t, root, "tools/backup.py", "#!/usr/bin/env python3\nif __name__ == '__main__':\n    pass\n")
	write(t, root, "lib/util.py", "def g():\n    return 2\n")
	write(t, root, "cmd/arc/main.go", "package main\n\nfunc main() {}\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "init")
	if _, err := Run(root, Options{Scan: true}); err != nil {
		t.Fatal(err)
	}
	reg := validate(t, root)
	got := map[string]string{}
	for _, c := range reg.Concepts {
		got[c.ID] = c.Kind
	}
	want := map[string]string{"jobs": "entrypoint", "tools": "", "lib": "", "arc": "entrypoint"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("kinds = %v, want %v", got, want)
	}
}

// TestScanMarksPackageScriptsAndOwnsIndexHTML guards arc-8qb: a folder of
// scripts that package.json scripts run (node, tsx) is an entry point,
// one no script runs is not, and the root index.html of a Vite app is
// owned by the draft holding the module it loads.
func TestScanMarksPackageScriptsAndOwnsIndexHTML(t *testing.T) {
	root := newRepo(t)
	write(t, root, "package.json", `{"scripts": {"icons": "node tools/gen-icons.mjs --out public", "check": "vitest run && tsx ./tools/check-links.ts"}}`)
	write(t, root, "tools/gen-icons.mjs", "import fs from 'node:fs'\nfs.writeFileSync('x', '')\n")
	write(t, root, "tools/check-links.ts", "console.log('ok')\n")
	write(t, root, "helpers/format.mjs", "export const f = 1\n")
	write(t, root, "index.html", "<!doctype html>\n<div id=\"root\"></div>\n<script type=\"module\" src=\"/src/main.tsx\"></script>\n")
	write(t, root, "vite.config.ts", "export default {}\n")
	write(t, root, "src/main.tsx", "import './App'\n")
	write(t, root, "src/App.tsx", "export default 1\n")
	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "init")
	res, err := Run(root, Options{Scan: true})
	if err != nil {
		t.Fatal(err)
	}
	reg := validate(t, root)
	kinds, paths := map[string]string{}, map[string]string{}
	for _, c := range reg.Concepts {
		kinds[c.ID], paths[c.ID] = c.Kind, strings.Join(c.Paths, ",")
	}
	if kinds["tools"] != "entrypoint" || kinds["helpers"] != "" {
		t.Errorf("kinds = %v, want tools entrypoint and helpers none", kinds)
	}
	if c := reg.Owner("index.html"); c == nil || c.ID != "src" {
		t.Errorf("index.html owner = %v, want src; paths %v", c, paths)
	}
	for _, n := range res.Notices {
		if strings.Contains(n, "root-level file") {
			t.Errorf("unexpected notice %q", n)
		}
	}
}
