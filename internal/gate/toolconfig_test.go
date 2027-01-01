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
// by default at any depth, and tool configuration needs no owner.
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
	r.write("scripts/build.ts", "export {}\n")
	rep := r.gate("all", "placement")
	got := findings(rep)
	if rep.Errors != 1 || !strings.Contains(got, "[placement] scripts/build.ts") {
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

// TestTestHelpersNeedNoOwner guards arc-clo: helpers in test directories
// (e2e/, cypress/, tests/) need no owner in placement, while other unowned
// files still fail it.
func TestTestHelpersNeedNoOwner(t *testing.T) {
	r := newRepo(t, toolConfigRegistry)
	r.write("src/main.ts", "export const x = 1\n")
	r.write("e2e/global-setup.ts", "export default async () => {}\n")
	r.write("e2e/pages/login-page.ts", "export class LoginPage {}\n")
	r.write("web/cypress/support/commands.ts", "export {}\n")
	r.write("tests/helpers/factory.py", "def make():\n    return 1\n")
	r.write("scripts/seed.ts", "export {}\n")
	rep := r.gate("all", "placement")
	got := findings(rep)
	if rep.Errors != 1 || !strings.Contains(got, "[placement] scripts/seed.ts") {
		t.Fatalf("errors %d, want only scripts/seed.ts:\n%s", rep.Errors, got)
	}
}
