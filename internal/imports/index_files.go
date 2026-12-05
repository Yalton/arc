package imports

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Yalton/arc/internal/gitx"
)

// indexSkipDirs are directory names the non-git fallback walk never enters:
// build output, caches and vendored dependencies.
var indexSkipDirs = map[string]bool{
	".git": true, ".godot": true, "bin": true, "obj": true, "node_modules": true, ".beads": true,
}

// indexFiles lists the repo-relative, slash-separated files under root whose
// extension (case-insensitive) is in exts, for building a language index.
//
// In a git repository it uses the repository's own file set (tracked plus
// untracked-not-ignored), so gitignored copies of the project, such as nested
// agent worktrees, are neither read nor offered as resolution targets.
// Outside git it walks root, skipping indexSkipDirs and nested checkouts
// (directories holding a .git entry).
func indexFiles(root string, exts ...string) []string {
	want := func(name string) bool {
		ext := filepath.Ext(name)
		for _, e := range exts {
			if strings.EqualFold(ext, e) {
				return true
			}
		}
		return false
	}
	if _, err := gitx.Root(root); err == nil {
		if files, err := gitx.Files(root); err == nil {
			var out []string
			for _, f := range files {
				if want(f) {
					out = append(out, f)
				}
			}
			return out
		}
	}
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if indexSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			if p != root {
				if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !d.Type().IsRegular() || !want(d.Name()) {
			return nil
		}
		if rel, err := filepath.Rel(root, p); err == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// readHead returns up to n bytes from the start of the repo-relative file rel.
func readHead(root, rel string, n int) []byte {
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	m, _ := f.Read(buf)
	return buf[:m]
}
