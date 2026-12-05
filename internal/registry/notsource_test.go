package registry

import "testing"

func TestIsNotSource(t *testing.T) {
	for p, want := range map[string]bool{
		"package-lock.json":               true,
		"web/package-lock.json":           true,
		"a/b/Cargo.lock":                  true,
		"go.sum":                          true,
		"svc/uv.lock":                     true,
		"internal/web/static/htmx.min.js": true,
		"static/site.min.css":             true,
		"static/app.js.map":               true,
		"vendor/lib/x.go":                 true,
		"web/node_modules/pkg/index.js":   true,
		"model/estimate-audit.jsonl":      true,
		"fixtures/oracle.csv":             true,
		"fixtures/oracle.tsv":             true,
		"assets/ship.gltf":                true,
		"scenes/Main.TSCN":                true,
		"res/theme.tres":                  true,
		"internal/web/static/htmx.js":     false,
		"src/main.go":                     false,
		"src/minimal.js":                  false,
		"package.json":                    false,
		"vendorish/x.go":                  false,
		"scripts/player.gd":               false,
		"src/lib.rs":                      false,
	} {
		if got := IsNotSource(p); got != want {
			t.Errorf("IsNotSource(%q) = %v, want %v", p, got, want)
		}
	}
}
