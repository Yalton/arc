package registry

import "slices"

// DefaultIgnore lists the tests, fixtures, docs, metadata, lockfiles and
// build manifests a registry with ignore_defaults: true exempts in addition
// to its own ignore list (arc-yhi). 'arc init' writes that key, so new
// registries stay short; older registries carry their own copy of this list
// and are unaffected.
var DefaultIgnore = []string{
	// tests and fixtures
	"**/*_test.go",
	"**/testdata/**",
	"**/test_*.py",
	"**/*_test.py",
	"**/conftest.py",
	"**/*.test.ts",
	"**/*.spec.ts",
	"**/*.test.tsx",
	"**/*.spec.tsx",
	"**/*.test.js",
	"**/*.spec.js",
	"**/__tests__/**",
	"**/*Tests.cs",
	"**/*Test.cs",
	"**/Tests/**",
	"**/test_*.gd",
	"**/*_test.gd",
	// third-party and generated
	"vendor/**",
	"node_modules/**",
	"**/node_modules/**",
	"**/__pycache__/**",
	"architecture/**",
	"likec4.config.json",
	// docs and repository metadata
	"docs/**",
	"*.md",
	"README*",
	"LICENSE*",
	".arch/**",
	".beads/**",
	".beads.*/**",
	".worktrees/**",
	".claude/**",
	".codex/**",
	".opencode/**",
	".agents/**",
	".gemini/**",
	".serena/**",
	".github/**",
	".gitea/**",
	".forgejo/**",
	".gitignore",
	".gitattributes",
	".fleet.json",
	".deploy.json",
	".vapula/**",
	".env.example",
	"*.example.yaml",
	// lockfiles at any depth, minified bundles
	"**/package-lock.json",
	"**/npm-shrinkwrap.json",
	"**/pnpm-lock.yaml",
	"**/yarn.lock",
	"**/bun.lock",
	"**/Cargo.lock",
	"**/go.sum",
	"**/poetry.lock",
	"**/uv.lock",
	"**/Pipfile.lock",
	"**/Gemfile.lock",
	"**/composer.lock",
	"**/*.min.js",
	"**/*.min.css",
	// build manifests & container/engine metadata
	"Dockerfile*",
	"compose*.yaml",
	"compose*.yml",
	"docker-compose*.yml",
	"Makefile",
	"Justfile",
	"go.mod",
	"pyproject.toml",
	"Cargo.toml",
	"package.json",
	"tsconfig*.json",
	"project.godot",
	// .NET solution, project and tool manifests at any depth (arc-7ni)
	"**/*.csproj",
	"**/*.fsproj",
	"**/*.vbproj",
	"**/*.sln",
	"**/*.slnx",
	"**/Directory.Build.props",
	"**/Directory.Build.targets",
	"**/Directory.Packages.props",
	"**/global.json",
	"**/nuget.config",
	"**/NuGet.Config",
	".config/dotnet-tools.json",
	"**/Properties/launchSettings.json",
	// nested JS manifests, editor, lint, format and runtime-version files
	"**/package.json",
	"**/tsconfig*.json",
	"**/.editorconfig",
	"**/.dockerignore",
	".devcontainer/**",
	".vscode/**",
	".husky/**",
	".nvmrc",
	".node-version",
	".npmrc",
	".tool-versions",
	".python-version",
	".prettierrc*",
	".prettierignore",
	".eslintrc*",
	".eslintignore",
	".oxlintrc.json",
	".stylelintrc*",
	"**/*.uid",
	"**/*.import",
}

// ToolConfig lists configuration written as code or settings (bundler,
// test-runner and Storybook config, ASP.NET appsettings) that a registry
// with ignore_defaults: true does not require an owner for (arc-7ni). Unlike
// ignored files they are still judged by every other check, so an env var
// a vite.config.ts reads is still reported by structure.
var ToolConfig = []string{
	"**/*.config.ts",
	"**/*.config.mts",
	"**/*.config.cts",
	"**/*.config.js",
	"**/*.config.mjs",
	"**/*.config.cjs",
	"**/appsettings*.json",
	".storybook/**",
	"**/.storybook/**",
}

// IsToolConfig reports whether path is tool configuration that needs no
// owner (ToolConfig), which applies only with ignore_defaults: true.
func (r *Registry) IsToolConfig(path string) bool {
	return r.IgnoreDefaults && matchAny(ToolConfig, path)
}

// IgnorePatterns returns every glob that exempts a file in r: the built-in
// list, DefaultIgnore when r opts in, and r's own ignore list.
func (r *Registry) IgnorePatterns() []string {
	out := slices.Clone(BuiltinIgnore)
	if r.IgnoreDefaults {
		out = append(out, DefaultIgnore...)
	}
	return append(out, r.Ignore...)
}
