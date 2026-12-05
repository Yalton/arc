package registry

import "testing"

func TestIsTest(t *testing.T) {
	for p, want := range map[string]bool{
		"internal/a/a_test.go":            true,
		"internal/a/a.go":                 false,
		"pkg/test_x.py":                   true,
		"pkg/x_test.py":                   true,
		"pkg/x.py":                        false,
		"web/app.test.ts":                 true,
		"web/app.spec.jsx":                true,
		"web/app.ts":                      false,
		"testdata/x.go":                   true,
		"internal/tests/helper.py":        true,
		"src/__tests__/a.js":              true,
		"internal/testing/helper.go":      false,
		"latest/x.go":                     false,
		"src/foo_tests.rs":                true,
		"src/foo_test.rs":                 true,
		"src/tests.rs":                    true,
		"src/lib.rs":                      false,
		"Game/CombatTests.cs":             true,
		"Game/Combat.cs":                  false,
		"scripts/test_player.gd":          true,
		"scripts/player_test.gd":          true,
		"Game/Tests/a.cs":                 true,
		"Tests/App.Tests/FooTests.cs":     true,
		"src/Foo/BarTest.cs":              true,
		"src/Foo/Bar.cs":                  false,
		"src/worldgen/landscape_tests.rs": true,
		"src/sim/tests.rs":                true,
		"src/sim/save.rs":                 false,
		"src/sim/contests.rs":             false,
		"src/x/test_a.gd":                 true,
	} {
		if got := IsTest(p); got != want {
			t.Errorf("IsTest(%q) = %v", p, got)
		}
	}
}
