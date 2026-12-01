package initcmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFleetProfiles(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "project.godot"), []byte("[application]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := DetectProjectTypes(root)
	if len(got) != 1 || got[0] != "game" {
		t.Fatalf("DetectProjectTypes = %v, want [game]", got)
	}

	res := &Result{}
	if err := ensureFleetProfile(root, "game", res); err != nil {
		t.Fatalf("ensureFleetProfile: %v", err)
	}
	if len(res.Created) != 1 || res.Created[0] != ".fleet.json" {
		t.Fatalf("Created = %v, want [.fleet.json]", res.Created)
	}
	// Idempotent: existing .fleet.json is never overwritten.
	res2 := &Result{}
	if err := ensureFleetProfile(root, "web-service", res2); err != nil {
		t.Fatalf("rerun ensureFleetProfile: %v", err)
	}
	if len(res2.Created) != 0 {
		t.Fatalf("expected no rewrite, got Created=%v", res2.Created)
	}
	types := ReadFleetTypes(root)
	if len(types) != 1 || types[0] != "game" {
		t.Fatalf("ReadFleetTypes = %v, want [game]", types)
	}

	// Unknown project type is rejected.
	if err := ensureFleetProfile(t.TempDir(), "bogus-type", &Result{}); err == nil {
		t.Fatalf("expected error for unknown project type")
	}
}
