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
	"*.csproj",
	"*.sln",
	"project.godot",
	"**/*.uid",
	"**/*.import",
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
