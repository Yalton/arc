package gitx

import (
	"os"
	"path/filepath"
	"strings"
)

// CacheName is the directory arc keeps its local cache in (signed policy,
// rule bundle, per-session hook state).
const CacheName = "arc-cache"

// LegacyCacheRel is where arc kept its cache before arc-bt4, relative to the
// working tree root. It is still used outside git repositories.
const LegacyCacheRel = ".arch/cache"

// CacheDir returns arc's cache directory for the working tree at root.
//
// In a git working tree the cache lives in that worktree's own git
// directory (<repo>/.git/arc-cache for the main worktree,
// <repo>/.git/worktrees/<id>/arc-cache for a linked one), so nothing appears
// in the working tree and 'git worktree remove' takes the cache with it
// (arc-bt4). Elsewhere it is <root>/.arch/cache.
func CacheDir(root string) string {
	if gd := GitDir(root); gd != "" {
		return filepath.Join(gd, CacheName)
	}
	return filepath.Join(root, filepath.FromSlash(LegacyCacheRel))
}

// GitDir returns the git directory of the working tree at root, read from
// root/.git without running git: the directory itself, or the target of a
// "gitdir:" file in a linked worktree or submodule. It returns "" when root
// is not the top of a git working tree.
func GitDir(root string) string {
	p := filepath.Join(root, ".git")
	fi, err := os.Stat(p)
	if err != nil {
		return ""
	}
	if fi.IsDir() {
		return p
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	target, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
	if !ok {
		return ""
	}
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	if fi, err := os.Stat(target); err != nil || !fi.IsDir() {
		return ""
	}
	return filepath.Clean(target)
}

// RemoveLegacyCache deletes the files arc wrote under root/.arch/cache before
// the cache moved into the git directory, and the directory itself when
// that leaves it empty. Other files are kept. It does nothing outside a git
// working tree, where .arch/cache is still the cache.
func RemoveLegacyCache(root string) {
	if GitDir(root) == "" {
		return
	}
	dir := filepath.Join(root, filepath.FromSlash(LegacyCacheRel))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := e.Name()
		if e.Type().IsRegular() && isArcCacheFile(n) {
			_ = os.Remove(filepath.Join(dir, n))
		}
	}
	_ = os.Remove(dir) // fails, harmlessly, unless empty
}

func isArcCacheFile(name string) bool {
	name = strings.TrimSuffix(name, ".tmp")
	return name == "policy.json" || name == "rules-bundle.json" ||
		strings.HasPrefix(name, "hook-") && strings.HasSuffix(name, ".json")
}
