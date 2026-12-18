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

// TestToolConfig guards arc-7ni: tool configuration needs no owner only in
// a registry with ignore_defaults, and nested .NET and JS manifests are
// ignored by default.
func TestToolConfig(t *testing.T) {
	r := &Registry{IgnoreDefaults: true}
	for _, p := range []string{"vite.config.ts", "web/playwright.config.ts", "src/Api/appsettings.Production.json", ".storybook/preview.tsx"} {
		if !r.IsToolConfig(p) || r.IsIgnored(p) {
			t.Errorf("%s: want tool config, not ignored", p)
		}
	}
	for _, p := range []string{"src/Api/Api.csproj", "App.slnx", "src/Directory.Build.props", ".devcontainer/devcontainer.json", "web/package.json"} {
		if !r.IsIgnored(p) {
			t.Errorf("%s: want ignored by default", p)
		}
	}
	if (&Registry{}).IsToolConfig("vite.config.ts") || r.IsToolConfig("src/config.ts") {
		t.Error("tool config needs ignore_defaults and a *.config.* name")
	}
}
