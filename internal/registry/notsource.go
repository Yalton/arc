package registry

import (
	"path"
	"strings"
)

// lockfiles are dependency lock files by base name, at any depth.
var lockfiles = map[string]bool{
	"package-lock.json": true, "npm-shrinkwrap.json": true, "pnpm-lock.yaml": true,
	"yarn.lock": true, "bun.lock": true, "bun.lockb": true,
	"Cargo.lock": true, "go.sum": true, "go.work.sum": true,
	"poetry.lock": true, "uv.lock": true, "Pipfile.lock": true, "pdm.lock": true,
	"Gemfile.lock": true, "composer.lock": true, "packages.lock.json": true,
	"Podfile.lock": true, "pubspec.lock": true, "mix.lock": true, "flake.lock": true,
	"gradle.lockfile": true,
}

// vendoredDirs are directory names whose contents are third-party code.
var vendoredDirs = map[string]bool{"vendor": true, "node_modules": true}

// minifiedSuffixes mark generated, minified or bundled-output files.
var minifiedSuffixes = []string{".min.js", ".min.mjs", ".min.css", ".js.map", ".css.map"}

// dataExts are asset and data file extensions: text formats an editor or
// tool writes (Godot scenes and resources, glTF models) rather than code a
// person maintains. Limits and standards do not apply to them.
var dataExts = map[string]bool{
	".gltf": true, ".tscn": true, ".tres": true, ".scn": true, ".res": true,
	".import": true, ".uid": true, ".svg": true, ".obj": true, ".mtl": true,
	// logs, fixtures and oracle tables
	".jsonl": true, ".ndjson": true, ".csv": true, ".tsv": true,
}

// IsNotSource reports whether a repo-relative path is a lockfile, vendored
// or minified file, or asset/data file rather than hand-written source. The
// size and standards checks skip these so a 7000-line package-lock.json or a
// vendored htmx.min.js does not count as the project's code. It is
// deliberately separate from the registry's ignore list, which also governs
// placement.
func IsNotSource(p string) bool {
	dir, base := path.Split(p)
	if lockfiles[base] {
		return true
	}
	for _, seg := range strings.Split(strings.Trim(dir, "/"), "/") {
		if vendoredDirs[seg] {
			return true
		}
	}
	lower := strings.ToLower(base)
	for _, s := range minifiedSuffixes {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return dataExts[path.Ext(lower)]
}
