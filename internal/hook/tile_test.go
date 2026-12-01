package hook

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Yalton/arc/internal/beads"
)

func TestPreWrite_TileContractBlocksOutsideAndReadOnly(t *testing.T) {
	root := t.TempDir()
	if out, err := exec.Command("git", "init", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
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
	mustWrite(".arch/registry.yaml", `version: 1
system:
  name: sundering
  summary: Test game
concepts:
  - id: combat
    name: Combat
    summary: Combat system
    paths: ["src/combat/**"]
    reason: Combat logic
  - id: ui
    name: UI
    summary: UI screens
    paths: ["src/ui/**"]
    reason: UI logic
modules:
  - id: audio-kit
    source: artifactory
    paths: ["addons/audio/**"]
    covers: ["audio"]
`)
	mustWrite("src/combat/Damage.cs", "public class Damage {}\n")
	mustWrite("src/combat/ICombat.cs", "public interface ICombat {}\n")
	mustWrite("src/ui/Hud.gd", "extends Control\n")
	mustWrite("addons/audio/AudioBus.gd", "extends Node\n")

	orig := activeTileContracts
	activeTileContracts = func(string) ([]beads.TileContract, error) {
		return []beads.TileContract{
			{
				BeadID:             "sun-7",
				AllowedPaths:       []string{"src/combat/**", "addons/audio/**"},
				ReadOnlyInterfaces: []string{"src/combat/ICombat.cs"},
			},
		}, nil
	}
	defer func() { activeTileContracts = orig }()

	now := time.Now()

	// 1. Allowed file inside tile passes.
	d := Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{"src/combat/Damage.cs"}}, now)
	if d.Deny {
		t.Fatalf("expected allowed path to pass, got deny: %s", d.Reason)
	}

	// 2. Locked core interface inside allowed_paths is denied with interface_change_needed.
	d = Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{"src/combat/ICombat.cs"}}, now)
	if !d.Deny || !strings.Contains(d.Reason, "interface_change_needed") {
		t.Fatalf("expected read_only_interface denial, got %+v", d)
	}

	// 3. File outside allowed_paths is denied.
	d = Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{"src/ui/Hud.gd"}}, now)
	if !d.Deny || !strings.Contains(d.Reason, "allowed_paths") {
		t.Fatalf("expected outside_allowed_paths denial, got %+v", d)
	}

	// 4. Artifactory module lock still wins even if included in allowed_paths.
	d = Decide(Event{Kind: PreWrite, Cwd: root, Paths: []string{"addons/audio/AudioBus.gd"}}, now)
	if !d.Deny || !strings.Contains(d.Reason, "audio-kit") {
		t.Fatalf("expected module lock denial to take precedence, got %+v", d)
	}
}
