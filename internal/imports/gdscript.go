package imports

import (
	"path"
	"regexp"
	"strings"
)

var (
	gdPreload      = regexp.MustCompile(`\b(?:preload|load)[ \t]*\([ \t]*["']([^"']+)["'][ \t]*\)`)
	gdExtendsPath  = regexp.MustCompile(`(?m)^[ \t]*extends[ \t]+["']([^"']+)["']`)
	gdExtendsClass = regexp.MustCompile(`(?m)^[ \t]*extends[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
	gdClassName    = regexp.MustCompile(`(?m)^[ \t]*class_name[ \t]+([A-Za-z_][A-Za-z0-9_]*)`)
)

// gdscriptImports extracts preload/load and extends references from a GDScript
// file and resolves res:// paths, relative paths, and class_name references to
// repository-relative paths.
func gdscriptImports(root, file string, data []byte, classIndex map[string]string, godotRoot string) []Import {
	stripped := stripGDComments(string(data))
	out := []Import{}
	seen := map[string]bool{}
	add := func(raw, resolved string, line int) {
		if resolved == file {
			return
		}
		key := raw + "\x00" + resolved
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Import{Path: resolved, Raw: raw, Line: line})
	}

	for _, m := range gdPreload.FindAllStringSubmatchIndex(stripped, -1) {
		raw := stripped[m[2]:m[3]]
		line := lineAt(stripped, m[2])
		add(raw, resolveGDPath(root, godotRoot, file, raw), line)
	}
	for _, m := range gdExtendsPath.FindAllStringSubmatchIndex(stripped, -1) {
		raw := stripped[m[2]:m[3]]
		line := lineAt(stripped, m[2])
		add(raw, resolveGDPath(root, godotRoot, file, raw), line)
	}
	for _, m := range gdExtendsClass.FindAllStringSubmatchIndex(stripped, -1) {
		cls := stripped[m[2]:m[3]]
		line := lineAt(stripped, m[2])
		if target, ok := classIndex[cls]; ok {
			add(cls, target, line)
		}
	}
	return out
}

// buildGDIndex maps GDScript `class_name` declarations in the repository's
// files (indexFiles) to repo-relative file paths, and finds the Godot project
// root: the shallowest directory containing project.godot, "" for root.
func buildGDIndex(root string) (classIndex map[string]string, godotRoot string) {
	classIndex = map[string]string{}
	godotDepth := -1
	for _, rel := range indexFiles(root, ".gd", ".godot") {
		if path.Base(rel) == "project.godot" {
			dir := path.Dir(rel)
			depth := 0
			if dir != "." {
				depth = strings.Count(dir, "/") + 1
			}
			if godotDepth < 0 || depth < godotDepth {
				godotDepth = depth
				godotRoot = dir
				if dir == "." {
					godotRoot = ""
				}
			}
			continue
		}
		if !strings.EqualFold(path.Ext(rel), ".gd") {
			continue
		}
		head := readHead(root, rel, 4096)
		if len(head) == 0 {
			continue
		}
		if m := gdClassName.FindStringSubmatch(stripGDComments(string(head))); m != nil {
			if _, exists := classIndex[m[1]]; !exists {
				classIndex[m[1]] = rel
			}
		}
	}
	return classIndex, godotRoot
}

func resolveGDPath(root, godotRoot, file, raw string) string {
	if strings.HasPrefix(raw, "res://") {
		p := strings.TrimPrefix(raw, "res://")
		candidates := []string{p}
		if godotRoot != "" {
			candidates = append([]string{path.Join(godotRoot, p)}, candidates...)
		}
		for _, c := range candidates {
			if clean, ok := inRepo(c); ok && isFile(root, clean) {
				return clean
			}
		}
		return ""
	}
	if clean, ok := inRepo(path.Join(path.Dir(file), raw)); ok && isFile(root, clean) {
		return clean
	}
	return ""
}

// stripGDComments blanks '#' comments outside string literals while preserving
// newlines so line numbers stay exact.
func stripGDComments(src string) string {
	b := []byte(src)
	n := len(b)
	for i := 0; i < n; i++ {
		switch b[i] {
		case '"', '\'':
			q := b[i]
			i++
			for i < n && b[i] != q && b[i] != '\n' {
				if b[i] == '\\' && i+1 < n {
					i++
				}
				i++
			}
		case '#':
			for i < n && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		}
	}
	return string(b)
}
