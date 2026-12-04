package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestSyncRendersArchitectureAfterRegistryEdit guards arc-b9a: after a
// registry edit, 'arc sync' alone must leave 'arc gate' passing.
func TestSyncRendersArchitectureAfterRegistryEdit(t *testing.T) {
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_SERVER_URL", "")
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.name", "test"},
		{"config", "user.email", "test@example.com"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "main.go"}, {"commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	t.Chdir(dir)
	if code, _, errOut := runArc("init", "--no-detect"); code != exitOK {
		t.Fatalf("init: code %d: %s", code, errOut)
	}
	regPath := filepath.Join(dir, ".arch", "registry.yaml")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := regexp.MustCompile(`(?m)^  summary:.*\n(    .*\n)*`).ReplaceAll(raw, []byte("  summary: Edited summary.\n"))
	if err := os.WriteFile(regPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := runArc("gate"); code == exitOK {
		t.Fatal("gate passed before sync; the test no longer reproduces a stale ARCHITECTURE.md")
	}
	if code, _, errOut := runArc("sync", "--push=false"); code != exitOK {
		t.Fatalf("sync: code %d: %s", code, errOut)
	}
	if code, out, errOut := runArc("gate"); code != exitOK {
		t.Fatalf("gate after sync: code %d:\n%s%s", code, out, errOut)
	}
}

// TestSyncStageLeavesUnrelatedEditsUnstaged: with --stage, arc sync stages a
// rendered file only when it had no unstaged edits of its own.
func TestSyncStageLeavesUnrelatedEditsUnstaged(t *testing.T) {
	t.Setenv("ARC_NO_USER_CONFIG", "1")
	t.Setenv("ARC_SERVER_URL", "")
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-q")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if code, _, errOut := runArc("init", "--no-detect"); code != exitOK {
		t.Fatalf("init: code %d: %s", code, errOut)
	}
	git("add", "-A")
	// main.go is unowned in the bare skeleton; skip init's pre-commit gate.
	git("-c", "core.hooksPath=/dev/null", "commit", "-qm", "init")

	regPath := filepath.Join(dir, ".arch", "registry.yaml")
	raw, _ := os.ReadFile(regPath)
	edited := regexp.MustCompile(`(?m)^  summary:.*\n(    .*\n)*`).ReplaceAll(raw, []byte("  summary: Edited summary.\n"))
	if err := os.WriteFile(regPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".arch/registry.yaml")
	f, err := os.OpenFile(filepath.Join(dir, "CLAUDE.md"), os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\nunrelated work in progress\n")
	f.Close()

	if code, _, errOut := runArc("sync", "--push=false", "--stage"); code != exitOK {
		t.Fatalf("sync --stage: code %d: %s", code, errOut)
	}
	staged := git("diff", "--cached", "--name-only")
	if !strings.Contains(staged, "ARCHITECTURE.md") {
		t.Errorf("ARCHITECTURE.md not staged; staged:\n%s", staged)
	}
	if strings.Contains(staged, "CLAUDE.md") {
		t.Errorf("CLAUDE.md with unrelated edits was staged:\n%s", staged)
	}
}
