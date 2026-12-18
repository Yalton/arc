package initcmd

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Yalton/arc/internal/imports"
)

// scriptMarkers match source that runs as a program when invoked directly.
// Files starting with a shebang are left out: AUDIT-DEAD already skips
// concepts holding one (arc-jt6).
var scriptMarkers = map[string]*regexp.Regexp{
	".py":  regexp.MustCompile(`(?m)^if\s+__name__\s*==\s*['"]__main__['"]\s*:`),
	".go":  regexp.MustCompile(`(?m)^package\s+main\b`),
	".js":  regexp.MustCompile(`require\.main\s*===?\s*module|import\.meta\.main`),
	".mjs": regexp.MustCompile(`import\.meta\.main`),
	".cjs": regexp.MustCompile(`require\.main\s*===?\s*module`),
	".ts":  regexp.MustCompile(`require\.main\s*===?\s*module|import\.meta\.main`),
}

// maxScriptRead bounds how much of a file the detector reads.
const maxScriptRead = 256 << 10

// scriptDetector reports whether a repo-relative file under root is a
// script run directly that has no shebang line: by its own main guard, or
// because a package.json script among files runs it (arc-8qb).
func scriptDetector(root string, files []string) func(string) bool {
	run := imports.PackageScriptFiles(files, osRead(root))
	return func(rel string) bool {
		if run[rel] {
			return true
		}
		re := scriptMarkers[strings.ToLower(path.Ext(rel))]
		if re == nil || strings.HasSuffix(rel, "_test.go") {
			return false
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || bytes.HasPrefix(data, []byte("#!")) {
			return false
		}
		if len(data) > maxScriptRead {
			data = data[:maxScriptRead]
		}
		return re.Match(data)
	}
}

// lineCounter returns the number of lines of a repo-relative file under
// root, 0 when it cannot be read.
func lineCounter(root string) func(string) int {
	return func(rel string) int {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return 0
		}
		return bytes.Count(data, []byte("\n"))
	}
}

// osRead reads repo-relative files under root.
func osRead(root string) imports.ReadFunc {
	return func(rel string) ([]byte, bool, error) {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, false, nil
		}
		return data, true, nil
	}
}

// htmlModuleRe matches the source of a <script type="module" src="...">.
var htmlModuleRe = regexp.MustCompile(`(?is)<script\b[^>]*\btype\s*=\s*["']module["'][^>]*\bsrc\s*=\s*["']([^"']+)["']|<script\b[^>]*\bsrc\s*=\s*["']([^"']+)["'][^>]*\btype\s*=\s*["']module["']`)

// htmlEntry returns the repo-relative module an index.html under root
// loads (Vite and similar bundlers: src="/src/main.tsx" is relative to
// the page's directory), "" if none.
func htmlEntry(root string) func(string) string {
	return func(rel string) string {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return ""
		}
		m := htmlModuleRe.FindStringSubmatch(string(data))
		if m == nil {
			return ""
		}
		src := m[1]
		if src == "" {
			src = m[2]
		}
		if strings.Contains(src, "://") || strings.HasPrefix(src, "//") {
			return ""
		}
		p := path.Join(path.Dir(rel), strings.TrimPrefix(src, "/"))
		if strings.HasPrefix(p, "../") {
			return ""
		}
		return p
	}
}
