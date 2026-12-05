package initcmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FleetConfig is the canonical .fleet.json schema declared by project-conventions.
type FleetConfig struct {
	Types []string `json:"types"`
}

// CanonicalProjectTypes lists the canonical project types from .fleet.json
// (project-conventions) plus library.
var CanonicalProjectTypes = map[string]bool{
	"game":           true,
	"game-kit":       true,
	"agent-tool":     true,
	"agent-pipeline": true,
	"web-service":    true,
	"infrastructure": true,
	"knowledge":      true,
	"orchestrator":   true,
	"library":        true,
	"plugin":         true,
}

// ReadFleetTypes reads the canonical project types from .fleet.json at root.
// Returns nil if .fleet.json does not exist or has no types.
func ReadFleetTypes(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, ".fleet.json"))
	if err != nil {
		return nil
	}
	var raw struct {
		Type  string   `json:"type"`
		Types []string `json:"types"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	var out []string
	for _, t := range raw.Types {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 && strings.TrimSpace(raw.Type) != "" {
		out = append(out, strings.TrimSpace(raw.Type))
	}
	return out
}

// DetectProjectTypes returns the repo's project types from .fleet.json if
// present, else infers a canonical type from repository files.
func DetectProjectTypes(root string) []string {
	if types := ReadFleetTypes(root); len(types) > 0 {
		return types
	}
	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		return err == nil
	}
	if exists("project.godot") {
		return []string{"game"}
	}
	if matches, _ := filepath.Glob(filepath.Join(root, "addons", "*", "plugin.cfg")); len(matches) > 0 {
		return []string{"game-kit"}
	}
	if isHostPlugin(root) {
		return []string{"plugin"}
	}
	if exists("Dockerfile") || exists("docker-compose.yml") || exists("compose.yaml") {
		return []string{"web-service"}
	}
	if exists("cmd") && exists("go.mod") {
		return []string{"agent-tool"}
	}
	if exists("pyproject.toml") || exists("package.json") || exists("go.mod") {
		return []string{"library"}
	}
	return nil
}

// isHostPlugin reports whether root, or a directory one level below it, holds
// a host application's plugin manifest: a Blender add-on manifest or a GNOME
// Shell extension metadata.json (identified by its "shell-version" key).
func isHostPlugin(root string) bool {
	for _, pattern := range []string{"blender_manifest.toml", "*/blender_manifest.toml"} {
		if matches, _ := filepath.Glob(filepath.Join(root, pattern)); len(matches) > 0 {
			return true
		}
	}
	for _, pattern := range []string{"metadata.json", "*/metadata.json"} {
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, m := range matches {
			data, err := os.ReadFile(m)
			if err != nil {
				continue
			}
			var meta map[string]json.RawMessage
			if json.Unmarshal(data, &meta) != nil {
				continue
			}
			if _, ok := meta["shell-version"]; ok {
				return true
			}
		}
	}
	return false
}

// canonicalTypeNames returns the canonical project types in sorted order.
func canonicalTypeNames() []string {
	names := make([]string, 0, len(CanonicalProjectTypes))
	for name := range CanonicalProjectTypes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ensureFleetProfile validates opts.ProjectType and writes .fleet.json if it
// does not already exist. Existing .fleet.json files are never overwritten.
func ensureFleetProfile(root, projectType string, res *Result) error {
	projectType = strings.TrimSpace(projectType)
	if projectType == "" {
		return nil
	}
	if !CanonicalProjectTypes[projectType] {
		return fmt.Errorf("unknown project type %q (valid: %s)", projectType, strings.Join(canonicalTypeNames(), ", "))
	}
	p := filepath.Join(root, ".fleet.json")
	if _, err := os.Stat(p); err == nil {
		res.notice(".fleet.json exists; left unchanged")
		return nil
	}
	data, err := json.MarshalIndent(FleetConfig{Types: []string{projectType}}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(p, append(data, '\n'), 0o644); err != nil {
		return err
	}
	res.created(".fleet.json")
	return nil
}
