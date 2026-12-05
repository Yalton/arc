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

func TestPluginProjectType(t *testing.T) {
	if !CanonicalProjectTypes["plugin"] {
		t.Fatalf("plugin is not a canonical project type")
	}
	root := t.TempDir()
	if err := ensureFleetProfile(root, "plugin", &Result{}); err != nil {
		t.Fatalf("ensureFleetProfile(plugin): %v", err)
	}
	if got := ReadFleetTypes(root); len(got) != 1 || got[0] != "plugin" {
		t.Fatalf("ReadFleetTypes = %v, want [plugin]", got)
	}
}

func TestDetectPluginProjects(t *testing.T) {
	write := func(t *testing.T, root, rel, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, rel, body string
		want            string
	}{
		{"blender add-on at root", "blender_manifest.toml", "id = \"x\"\n", "plugin"},
		{"blender add-on in package dir", "rastersheet/blender_manifest.toml", "id = \"x\"\n", "plugin"},
		{"gnome shell extension", "extension/metadata.json", `{"uuid":"x@y","shell-version":["46"]}`, "plugin"},
		{"plain metadata.json is not a plugin", "data/metadata.json", `{"name":"x"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write(t, root, tc.rel, tc.body)
			got := DetectProjectTypes(root)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("DetectProjectTypes = %v, want none", got)
				}
				return
			}
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("DetectProjectTypes = %v, want [%s]", got, tc.want)
			}
		})
	}
}
