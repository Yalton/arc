package imports

import (
	"encoding/json"
	"path"
	"strings"
)

// scriptExts are the extensions of files a package.json script runs as a
// program (node tools/x.mjs, tsx scripts/y.ts, python z.py, bash w.sh).
var scriptExts = map[string]bool{
	".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".mts": true, ".cts": true,
	".py": true, ".sh": true,
}

// PackageScriptFiles returns the repo files that the "scripts" of the
// package.json files among files run directly: an argument naming a
// script file, resolved against the package.json's directory. Such a file
// is a program entry point, so nothing importing it is expected (arc-8qb).
// Unreadable or malformed manifests are skipped.
func PackageScriptFiles(files []string, read ReadFunc) map[string]bool {
	have := make(map[string]bool, len(files))
	for _, f := range files {
		have[f] = true
	}
	out := map[string]bool{}
	for _, f := range files {
		if path.Base(f) != "package.json" || strings.Contains("/"+f, "/node_modules/") {
			continue
		}
		data, ok, err := read(f)
		if err != nil || !ok {
			continue
		}
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) != nil {
			continue
		}
		dir := path.Dir(f)
		for _, cmd := range pkg.Scripts {
			for _, tok := range strings.FieldsFunc(cmd, func(r rune) bool {
				return r == ' ' || r == '\t' || r == '&' || r == '|' || r == ';' || r == '(' || r == ')' || r == '"' || r == '\''
			}) {
				if strings.HasPrefix(tok, "-") || !scriptExts[strings.ToLower(path.Ext(tok))] {
					continue
				}
				if p := path.Join(dir, tok); have[p] {
					out[p] = true
				}
			}
		}
	}
	return out
}
