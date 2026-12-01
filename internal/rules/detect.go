package rules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// StackProfile is the deterministic output of 'arc detect' (Tier 1, zero LLM).
type StackProfile struct {
	Tags         []string `json:"tags"`
	UnmappedDeps []string `json:"unmapped_deps,omitempty"`
}

var (
	csprojRefRe = regexp.MustCompile(`<PackageReference\s+Include="([^"]+)"(?:\s+Version="([^"]+)")?`)
	cargoDepRe  = regexp.MustCompile(`(?m)^([A-Za-z0-9_-]+)\s*=\s*(?:"([^"]+)"|\{[^}]*version\s*=\s*"([^"]+)")`)
)

// knownMappedDeps are dependencies already covered by curated Tier 1 packs.
var knownMappedDeps = map[string]bool{
	"fastapi": true, "uvicorn": true, "pydantic": true, "ruff": true, "pytest": true,
	"react": true, "react-dom": true, "next": true, "vite": true, "typescript": true,
	"bevy": true, "serde": true, "tokio": true,
	"godot.net.sdk": true, "microsoft.aspnetcore.app": true,
}

// DetectStack inspects repository manifests deterministically and returns
// composable stack tags ([base], [lang:*], [fw:*], [type:*]) plus any unmapped
// major dependencies for passive display / explicit operator [Pull Pack].
func DetectStack(root string) StackProfile {
	tags := map[string]bool{"base": true}
	unmapped := map[string]bool{}

	exists := func(rel string) bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		return err == nil
	}

	// 1. .fleet.json canonical project types -> type:<t>
	if data, err := os.ReadFile(filepath.Join(root, ".fleet.json")); err == nil {
		var fleet struct {
			Type  string   `json:"type"`
			Types []string `json:"types"`
		}
		if json.Unmarshal(data, &fleet) == nil {
			for _, t := range fleet.Types {
				if t = strings.TrimSpace(t); t != "" {
					tags["type:"+strings.ToLower(t)] = true
				}
			}
			if fleet.Type != "" {
				tags["type:"+strings.ToLower(strings.TrimSpace(fleet.Type))] = true
			}
		}
	}

	// 2. Go
	if exists("go.mod") {
		tags["lang:go"] = true
	}

	// 3. Godot + C# / GDScript
	if exists("project.godot") {
		tags["fw:godot-4"] = true
		if matches, _ := filepath.Glob(filepath.Join(root, "*.csproj")); len(matches) > 0 {
			tags["lang:csharp"] = true
		}
		if gdMatches, _ := filepath.Glob(filepath.Join(root, "**/*.gd")); len(gdMatches) > 0 {
			tags["lang:gdscript"] = true
		}
		if gdTop, _ := filepath.Glob(filepath.Join(root, "*.gd")); len(gdTop) > 0 {
			tags["lang:gdscript"] = true
		}
	}
	if csprojs, _ := filepath.Glob(filepath.Join(root, "*.csproj")); len(csprojs) > 0 {
		tags["lang:csharp"] = true
		for _, p := range csprojs {
			if data, err := os.ReadFile(p); err == nil {
				s := string(data)
				if strings.Contains(s, "Microsoft.NET.Sdk.Web") || strings.Contains(s, "Microsoft.AspNetCore") {
					tags["fw:aspnet"] = true
				}
				if strings.Contains(s, "Godot.NET.Sdk") {
					tags["fw:godot-4"] = true
				}
				for _, m := range csprojRefRe.FindAllStringSubmatch(s, -1) {
					dep := m[1]
					if !knownMappedDeps[strings.ToLower(dep)] {
						if m[2] != "" {
							unmapped[dep+"@"+m[2]] = true
						} else {
							unmapped[dep] = true
						}
					}
				}
			}
		}
	}

	// 4. Python (pyproject.toml / requirements.txt)
	if data, err := os.ReadFile(filepath.Join(root, "pyproject.toml")); err == nil {
		tags["lang:python"] = true
		lower := strings.ToLower(string(data))
		if strings.Contains(lower, "fastapi") {
			tags["fw:fastapi"] = true
		}
	} else if data, err := os.ReadFile(filepath.Join(root, "requirements.txt")); err == nil {
		tags["lang:python"] = true
		if strings.Contains(strings.ToLower(string(data)), "fastapi") {
			tags["fw:fastapi"] = true
		}
	}

	// 5. TypeScript / JavaScript (package.json)
	if data, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
		tags["lang:ts"] = true
		var pkg struct {
			Dependencies map[string]string `json:"dependencies"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			for name, ver := range pkg.Dependencies {
				low := strings.ToLower(name)
				if low == "react" || low == "next" {
					tags["fw:react"] = true
				}
				if !knownMappedDeps[low] && !strings.HasPrefix(low, "@types/") {
					unmapped[name+"@"+strings.TrimLeft(ver, "^~")] = true
				}
			}
		}
	}

	// 6. Rust (Cargo.toml)
	if data, err := os.ReadFile(filepath.Join(root, "Cargo.toml")); err == nil {
		tags["lang:rust"] = true
		s := string(data)
		if strings.Contains(strings.ToLower(s), "bevy") {
			tags["fw:bevy"] = true
		}
		if idx := strings.Index(s, "[dependencies]"); idx >= 0 {
			sec := s[idx:]
			if next := strings.Index(sec[14:], "\n["); next >= 0 {
				sec = sec[:14+next]
			}
			for _, m := range cargoDepRe.FindAllStringSubmatch(sec, -1) {
				dep := m[1]
				ver := m[2]
				if ver == "" {
					ver = m[3]
				}
				if !knownMappedDeps[strings.ToLower(dep)] {
					if ver != "" {
						unmapped[dep+"@"+ver] = true
					} else {
						unmapped[dep] = true
					}
				}
			}
		}
	}

	out := StackProfile{
		Tags:         sortedKeys(tags),
		UnmappedDeps: sortedKeys(unmapped),
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
