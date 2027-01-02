package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBaselineWritesFile(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "fake-tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nprintf 'b.go:2:1: two\\na.go:7:3: one\\na.go:9:3: one\\n'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	reg := "version: 1\nsystem: {name: x, summary: x}\nchecks:\n" +
		"  - id: lint\n    command: [" + tool + "]\n    baseline: true\n" +
		"  - id: strict\n    command: [" + tool + "]\n    baseline: false\n"
	if err := os.MkdirAll(filepath.Join(root, ".arch"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".arch", "registry.yaml"), []byte(reg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)

	code, out, errOut := runArc("baseline", "lint")
	want := "checks.lint: 3 finding(s) accepted in .arch/baseline/lint.txt (3 added, 0 removed)\n" +
		"newly accepted:\n  a.go: one\n  a.go: one\n  b.go: two\n"
	if code != exitOK || out != want {
		t.Fatalf("code %d out %q err %q", code, out, errOut)
	}
	data, _ := os.ReadFile(filepath.Join(root, ".arch", "baseline", "lint.txt"))
	if string(data) != "a.go: one\na.go: one\nb.go: two\n" {
		t.Fatalf("baseline %q", data)
	}

	code, out, _ = runArc("--json", "baseline", "checks.lint")
	var res struct {
		Findings, Added, Removed int
		AddedSample              []string `json:"added_sample"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &res) != nil || res.Findings != 3 || res.Added != 0 ||
		res.AddedSample == nil || len(res.AddedSample) != 0 {
		t.Fatalf("code %d out %q", code, out)
	}

	if code, _, errOut = runArc("gate", "--all", "--only", "checks.lint"); code != exitOK {
		t.Fatalf("gate after baseline: code %d err %q", code, errOut)
	}
	// Many new findings: the sample is capped, and --json carries it.
	var many strings.Builder
	for i := 0; i < 7; i++ {
		fmt.Fprintf(&many, "printf 'c%d.go:1: new\\n'\n", i)
	}
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+many.String()+"exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runArc("--json", "baseline", "lint")
	if code != exitOK || json.Unmarshal([]byte(out), &res) != nil || res.Added != 7 || res.Removed != 3 ||
		strings.Join(res.AddedSample, ",") != "c0.go: new,c1.go: new,c2.go: new,c3.go: new,c4.go: new" {
		t.Fatalf("code %d out %q", code, out)
	}

	for _, args := range [][]string{{"baseline"}, {"baseline", "nope"}, {"baseline", "strict"}} {
		if code, _, _ := runArc(args...); code != exitUsage {
			t.Errorf("%v: code %d", args, code)
		}
	}
}

// arc baseline --builtin needs approval to record new legacy findings and
// then lets gate --all pass (arc-0d9).
func TestBaselineBuiltin(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	reg := "version: 1\nsystem: {name: x, summary: x}\nignore: [\".arch/**\"]\nlimits: {file_lines: 3}\n" +
		"concepts:\n  - {id: app, name: App, summary: App., paths: [\"app/**\"]}\n"
	for path, data := range map[string]string{
		".arch/registry.yaml": reg,
		"app/big.py":          strings.Repeat("x = 1\n", 6),
	} {
		p := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	t.Setenv("ARC_APPROVED", "")
	if code, out, _ := runArc("baseline", "--builtin"); code != exitViolations || !strings.Contains(out, "app/big.py: lines 6 (was 0)") {
		t.Fatalf("unapproved: code %d out %q", code, out)
	}
	if code, _, _ := runArc("gate", "--all", "--only", "size"); code != exitViolations {
		t.Fatalf("gate --all before the baseline: code %d", code)
	}
	t.Setenv("ARC_APPROVED", "1")
	code, out, _ := runArc("--json", "baseline", "--builtin")
	var res struct {
		Written bool `json:"written"`
		Files   int  `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || code != exitOK || !res.Written || res.Files != 1 {
		t.Fatalf("approved: code %d out %q", code, out)
	}
	if code, out, _ := runArc("gate", "--all", "--only", "size"); code != exitOK {
		t.Fatalf("gate --all after the baseline: code %d out %q", code, out)
	}
	for _, args := range [][]string{{"baseline", "--builtin", "--only", "nope"}, {"baseline", "--builtin", "extra"}} {
		if code, _, _ := runArc(args...); code != exitUsage {
			t.Errorf("%v: code %d", args, code)
		}
	}
	if code, out, _ := runArc("baseline", "--builtin", "--only", "size,standards"); code != exitOK {
		t.Fatalf("--only size,standards: code %d out %q", code, out)
	}

	// --staged records the index, not the unstaged growth on top of it.
	if out, err := exec.Command("git", "-C", root, "add", "-A").CombinedOutput(); err != nil {
		t.Fatalf("git add: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "big.py"), []byte(strings.Repeat("x = 1\n", 9)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARC_APPROVED", "")
	if code, out, _ := runArc("baseline", "--builtin", "--staged"); code != exitOK {
		t.Errorf("--staged: code %d out %q", code, out)
	}
	if code, out, _ := runArc("baseline", "--builtin"); code != exitViolations || !strings.Contains(out, "app/big.py: lines 9 (was 6)") {
		t.Errorf("working tree: code %d out %q", code, out)
	}
}

// An unapproved arc baseline --builtin still drops the entry of a deleted
// file while a new finding waits for approval, and gate hints at stale
// entries until then (arc-u6e).
func TestBaselineBuiltinDropsWhilePending(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	reg := "version: 1\nsystem: {name: x, summary: x}\nignore: [\".arch/**\"]\nlimits: {file_lines: 3}\n" +
		"concepts:\n  - {id: app, name: App, summary: App., paths: [\"app/**\"]}\n"
	write := func(path, data string) {
		p := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".arch/registry.yaml", reg)
	write("app/old.py", strings.Repeat("x = 1\n", 6))
	t.Chdir(root)
	t.Setenv("ARC_APPROVED", "1")
	if code, out, _ := runArc("baseline", "--builtin"); code != exitOK {
		t.Fatalf("approved: code %d out %q", code, out)
	}
	if _, out, _ := runArc("gate", "--all", "--only", "baseline"); strings.Contains(out, "no longer exist") {
		t.Fatalf("hint with no stale entries: %q", out)
	}

	if err := os.Remove(filepath.Join(root, "app", "old.py")); err != nil {
		t.Fatal(err)
	}
	write("app/new.py", strings.Repeat("y = 2\n", 6))
	t.Setenv("ARC_APPROVED", "")
	if code, out, _ := runArc("gate", "--all", "--only", "baseline"); code != exitOK || !strings.Contains(out, "1 baseline entries name files that no longer exist (app/old.py)") {
		t.Fatalf("stale hint: code %d out %q", code, out)
	}
	code, out, _ := runArc("baseline", "--builtin")
	if code != exitViolations || !strings.Contains(out, "wrote only the lowered or dropped entries") || !strings.Contains(out, "app/new.py: lines 6 (was 0)") {
		t.Fatalf("unapproved with a drop and a raise: code %d out %q", code, out)
	}
	data, err := os.ReadFile(filepath.Join(root, ".arch", "baseline.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "app/old.py") || strings.Contains(string(data), "app/new.py") {
		t.Fatalf("baseline should drop old.py and not add new.py:\n%s", data)
	}
	if _, out, _ := runArc("gate", "--all", "--only", "baseline"); strings.Contains(out, "no longer exist") {
		t.Fatalf("hint after the drop: %q", out)
	}
}
