package registry

import "testing"

// TestIgnoreDefaultsOptIn guards arc-yhi: DefaultIgnore applies only when
// the registry sets ignore_defaults, on top of its own ignore list.
func TestIgnoreDefaultsOptIn(t *testing.T) {
	old, err := Parse([]byte("version: 1\nignore: [\"gen/**\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	opted, err := Parse([]byte("version: 1\nignore_defaults: true\nignore: [\"gen/**\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path       string
		old, opted bool
	}{
		{"docs/x.txt", false, true},
		{"pkg/a_test.go", false, true},
		{"gen/x.go", true, true},
		{".arch/registry.yaml", true, true},
		{"pkg/a.go", false, false},
	} {
		if got := old.IsIgnored(c.path); got != c.old {
			t.Errorf("without defaults %s: got %v", c.path, got)
		}
		if got := opted.IsIgnored(c.path); got != c.opted {
			t.Errorf("with defaults %s: got %v", c.path, got)
		}
	}
}
