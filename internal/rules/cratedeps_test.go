package rules

import (
	"sort"
	"strings"
	"testing"
)

func TestCargoDependencyNames(t *testing.T) {
	got := cargoDependencyNames(`[package]
name = "game"
version = "0.1.0"

[dependencies]
bevy = { workspace = true }
serde.workspace = true
"rand" = "0.8"

[dependencies.bevy_rapier3d]
version = "0.27"

[target.'cfg(target_os = "linux")'.dependencies]
ash = "0.37"

[dev-dependencies]
criterion = "0.5"

[workspace.dependencies]
tokio = "1"

[[bin]]
name = "notadep"

[features]
default = []
`)
	var names []string
	for n := range got {
		names = append(names, n)
	}
	sort.Strings(names)
	if want := "ash bevy bevy_rapier3d criterion rand serde"; strings.Join(names, " ") != want {
		t.Errorf("deps = %v, want %s", names, want)
	}
}

func TestCrateDepsScopesRuleToNearestManifest(t *testing.T) {
	files := map[string]string{
		"Cargo.toml":              "[workspace]\nmembers = [\"crates/*\"]\n[workspace.dependencies]\nbevy = \"0.14\"\n",
		"crates/game/Cargo.toml":  "[dependencies]\nbevy = { workspace = true }\n",
		"crates/ecs/Cargo.toml":   "[dependencies.bevy_ecs]\nversion = \"0.14\"\n",
		"crates/layer/Cargo.toml": "[dependencies]\nash = \"0.37\"\nbevyish = \"1\"\n",
	}
	reads := 0
	c := newCrateDeps(func(p string) ([]byte, bool, error) {
		reads++
		s, ok := files[p]
		return []byte(s), ok, nil
	})
	r := Rule{CrateDeps: []string{"bevy"}}
	for p, want := range map[string]bool{
		"crates/game/src/main.rs":         true,
		"crates/game/src/systems/move.rs": true,
		"crates/ecs/src/lib.rs":           true,
		"crates/layer/src/lib.rs":         false,
		"build.rs":                        false, // workspace root declares, does not depend
	} {
		if got := c.allows(r, p); got != want {
			t.Errorf("allows(%s) = %v, want %v", p, got, want)
		}
	}
	before := reads
	c.allows(r, "crates/game/src/systems/move.rs")
	if reads != before {
		t.Errorf("manifest lookups must be cached, read %d more files", reads-before)
	}
	if !c.allows(Rule{}, "crates/layer/src/lib.rs") {
		t.Error("a rule without crate_deps applies everywhere")
	}
}
