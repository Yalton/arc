package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConceptAdd guards arc-xza: arc concept add appends a valid concept
// without touching the rest of the file, renders, and refuses an invalid
// one, leaving the registry unchanged.
func TestConceptAdd(t *testing.T) {
	root := moduleRepo(t, moduleRegistry, "src/main.go", "tools/backup.py")
	regPath := filepath.Join(root, ".arch", "registry.yaml")

	code, out, errOut := runArc("concept", "add", "tools", "--summary", "Backup scripts: run by cron.",
		"--reason", "Standalone ops scripts", "--path", "tools/**", "--kind", "entrypoint")
	if code != exitOK || !strings.Contains(out, "concept add: tools owns [tools/**]") {
		t.Fatalf("add: code %d out %q err %q", code, out, errOut)
	}
	data, _ := os.ReadFile(regPath)
	want := strings.Replace(moduleRegistry, "    paths: [\"src/**\"]\n",
		"    paths: [\"src/**\"]\n  - id: tools\n    name: Tools\n    summary: 'Backup scripts: run by cron.'\n    reason: Standalone ops scripts\n    kind: entrypoint\n    paths: [\"tools/**\"]\n", 1)
	if string(data) != want {
		t.Fatalf("registry:\n%s\nwant:\n%s", data, want)
	}
	if code, out, _ := runArc("validate"); code != exitOK {
		t.Fatalf("validate after add: %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "ARCHITECTURE.md")); err != nil {
		t.Errorf("add did not render: %v", err)
	}

	if code, _, errOut := runArc("concept", "add", "tools", "--summary", "x", "--reason", "y", "--path", "tools/**"); code != exitUsage || !strings.Contains(errOut, "already exists") {
		t.Errorf("duplicate: code %d err %q", code, errOut)
	}
	code, out, _ = runArc("concept", "add", "ghost", "--summary", "x", "--reason", "y", "--path", "nowhere/**")
	if code != exitViolations || !strings.Contains(out, "registry left unchanged") {
		t.Errorf("unmatched path: code %d out %q", code, out)
	}
	if after, _ := os.ReadFile(regPath); string(after) != want {
		t.Errorf("failed add changed the registry:\n%s", after)
	}
	for _, args := range [][]string{{"concept"}, {"concept", "add"}, {"concept", "add", "x", "--reason", "y", "--path", "a"}, {"concept", "add", "x", "--summary", "s", "--path", "a"}, {"concept", "add", "x", "--summary", "s", "--reason", "r"}} {
		if code, _, _ := runArc(args...); code != exitUsage {
			t.Errorf("%v: code %d", args, code)
		}
	}
}

// TestConceptPromote guards arc-fkf through the CLI.
func TestConceptPromote(t *testing.T) {
	reg := strings.Replace(moduleRegistry, "    paths: [\"src/**\"]\n", "    paths: [\"src/**\"]\n    draft: true\n", 1)
	moduleRepo(t, reg, "src/main.go")
	if code, out, errOut := runArc("concept", "promote", "game", "--summary", "The game loop.", "--reason", "Core of the product"); code != exitOK || !strings.Contains(out, "no longer a draft") {
		t.Fatalf("promote: %d %q %q", code, out, errOut)
	}
	data, _ := os.ReadFile(".arch/registry.yaml")
	if strings.Contains(string(data), "draft: true") || !strings.Contains(string(data), "reason: Core of the product") || !strings.Contains(string(data), "# keep files short") {
		t.Errorf("registry:\n%s", data)
	}
	if code, _, errOut := runArc("concept", "promote", "game", "--summary", "x", "--reason", "y"); code != exitUsage || !strings.Contains(errOut, "not a draft") {
		t.Errorf("again: %d %q", code, errOut)
	}
	if code, _, _ := runArc("concept", "promote", "game", "--summary", "x"); code != exitUsage {
		t.Errorf("missing reason: %d", code)
	}
}
