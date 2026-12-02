package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestV02_E2E_InitScanAuditAndDefaultGateOnCSharpFixture(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.name", "test")
	runGit("config", "user.email", "test@example.com")

	mustWrite := func(rel, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Build a multi-subsystem Godot/C# repo under capital 'Scripts/' with:
	// - cycle between Combat <-> UI
	// - scattered config read in Combat
	// - oversized file (> 1000 lines) in Core
	mustWrite("project.godot", "[application]\nconfig/name=\"DemoGame\"\n")
	mustWrite("Scripts/Combat/Attack.cs", `using System;
using Demo.UI;
namespace Demo.Combat;
public class Attack {
    public string Key() => Environment.GetEnvironmentVariable("API_KEY");
}
`)
	mustWrite("Scripts/UI/Hud.cs", `using Demo.Combat;
namespace Demo.UI;
public class Hud {}
`)
	var big strings.Builder
	big.WriteString("namespace Demo.Core;\npublic class GodClass {\n")
	for i := 0; i < 1050; i++ {
		big.WriteString("    public int X" + strings.Repeat("0", 1) + " = 1;\n")
	}
	big.WriteString("}\n")
	mustWrite("Scripts/Core/GodClass.cs", big.String())

	runGit("add", ".")
	runGit("commit", "-m", "initial")

	origWD, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 1. arc init --scan --no-detect -> decomposes Scripts/ into combat, core, ui.
	var stdout, stderr bytes.Buffer
	code := run([]string{"init", "--scan", "--no-detect"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("arc init failed (%d): stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	regRaw, err := os.ReadFile(filepath.Join(dir, ".arch", "registry.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	regStr := string(regRaw)
	for _, want := range []string{`id: "combat"`, `id: "core"`, `id: "ui"`} {
		if !strings.Contains(regStr, want) {
			t.Errorf("expected Scripts/ decomposed into %q, got:\n%s", want, regStr)
		}
	}

	// 2. arc audit -> plain text prints Architecture findings + Oversized files.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"audit"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("arc audit failed (%d): stderr=%s", code, stderr.String())
	}
	auditText := stdout.String()
	for _, want := range []string{
		"Architecture findings:",
		"AUDIT-CYCLES",
		"AUDIT-SCATTERED-CONFIG",
		"Oversized files / functions:",
		"Scripts/Core/GodClass.cs",
	} {
		if !strings.Contains(auditText, want) {
			t.Errorf("arc audit text missing %q:\n%s", want, auditText)
		}
	}

	// 3. arc gate --all -> enabled-by-default analyzers block on AUDIT-CYCLES & oversized file.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"gate", "--all"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("expected arc gate --all to exit 1 (violations), got %d\nstdout=%s\nstderr=%s", code, stdout.String(), stderr.String())
	}
	gateOut := stdout.String()
	if !strings.Contains(gateOut, "AUDIT-CYCLES") || !strings.Contains(gateOut, "Scripts/Core/GodClass.cs") {
		t.Errorf("arc gate --all missing expected findings:\n%s", gateOut)
	}
}
