package initcmd

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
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
// script run directly that has no shebang line.
func scriptDetector(root string) func(string) bool {
	return func(rel string) bool {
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
