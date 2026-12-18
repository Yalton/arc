package gate

import (
	"strings"
	"testing"
)

const toolConfigRegistry = `version: 1
system: {name: demo}
ignore_defaults: true
concepts:
  - id: app
    paths: ["src/**"]
`

// TestToolConfigNeedsNoOwner guards arc-7ni: build manifests are ignored
// by default at any depth, tool configuration needs no owner, and an env
// var the configuration reads is still reported by structure.
func TestToolConfigNeedsNoOwner(t *testing.T) {
	r := newRepo(t, toolConfigRegistry)
	r.write("src/main.ts", "export const x = 1\n")
	for _, f := range []string{
		"Shop.slnx", "Directory.Build.props", "global.json", ".editorconfig", ".dockerignore", ".nvmrc",
		".config/dotnet-tools.json", ".devcontainer/devcontainer.json", "api/Shop.Api/Shop.Api.csproj",
		"api/Shop.Api/Properties/launchSettings.json", "web/package.json",
		"api/Shop.Api/appsettings.json", "api/Shop.Api/appsettings.Development.json",
		".storybook/main.ts", "playwright.config.ts",
	} {
		r.write(f, "{}\n")
	}
	r.write("vite.config.ts", "export default { port: process.env.SHOP_PORT }\n")
	r.write("scripts/build.ts", "export {}\n")
	rep := r.gate("all", "placement", "structure")
	got := findings(rep)
	if rep.Errors != 2 || !strings.Contains(got, "[placement] scripts/build.ts") ||
		!strings.Contains(got, `env var "SHOP_PORT" is not registered`) {
		t.Fatalf("errors %d:\n%s", rep.Errors, got)
	}
}

// TestReviewOrder: whole-tree findings list defects before placement.
func TestReviewOrder(t *testing.T) {
	fs := []Finding{{Check: "placement", Path: "a"}, {Check: "leaks", Path: "b"}, {Check: "placement", Path: "c"},
		{Check: "checks.lint", Path: "d"}, {Check: "analyzers", Path: "e"}}
	var got []string
	for _, f := range ReviewOrder(fs) {
		got = append(got, f.Path)
	}
	if strings.Join(got, "") != "bedac" {
		t.Errorf("order = %v", got)
	}
	if s := CheckSummary(fs); s != "leaks 1, analyzers 1, checks.lint 1, placement 2" {
		t.Errorf("summary = %q", s)
	}
}
