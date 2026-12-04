package gitx

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCacheDir guards arc-bt4: the cache lives in the worktree's git
// directory, never in a linked worktree's files, and .arch/cache is kept
// only outside git.
func TestCacheDir(t *testing.T) {
	repo := newRepo(t)
	if got, want := CacheDir(repo), filepath.Join(repo, ".git", CacheName); got != want {
		t.Errorf("main worktree: CacheDir = %s, want %s", got, want)
	}

	wt := filepath.Join(repo, ".worktrees", "feature")
	git(t, repo, "worktree", "add", "-q", wt, "-b", "feature")
	got := CacheDir(wt)
	rel, err := filepath.Rel(wt, got)
	if err != nil || !filepath.IsAbs(got) || rel == CacheName || filepath.Dir(rel) == "." {
		t.Errorf("linked worktree: CacheDir = %s is inside the worktree", got)
	}
	if filepath.Base(got) != CacheName || filepath.Base(filepath.Dir(filepath.Dir(got))) != "worktrees" {
		t.Errorf("linked worktree: CacheDir = %s, want <repo>/.git/worktrees/<id>/%s", got, CacheName)
	}

	plain := t.TempDir()
	if got, want := CacheDir(plain), filepath.Join(plain, ".arch", "cache"); got != want {
		t.Errorf("no git: CacheDir = %s, want %s", got, want)
	}
}

func TestRemoveLegacyCache(t *testing.T) {
	repo := newRepo(t)
	legacy := filepath.Join(repo, ".arch", "cache")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"policy.json", "rules-bundle.json", "hook-abc.json", "policy.json.tmp"} {
		if err := os.WriteFile(filepath.Join(legacy, n), []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	RemoveLegacyCache(repo)
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Errorf("legacy cache dir still present: %v", err)
	}

	// A file arc did not write is kept, and so is the directory.
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(legacy, "notes.txt")
	if err := os.WriteFile(keep, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	RemoveLegacyCache(repo)
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("foreign file removed: %v", err)
	}

	// Outside git, .arch/cache is the cache and stays.
	plain := t.TempDir()
	p := filepath.Join(plain, ".arch", "cache", "policy.json")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	RemoveLegacyCache(plain)
	if _, err := os.Stat(p); err != nil {
		t.Errorf("non-git cache removed: %v", err)
	}
}
