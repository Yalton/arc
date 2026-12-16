package gitx

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMessageLog(t *testing.T) {
	root := newRepo(t)
	if msgs, err := MessageLog(root, ""); err != nil || msgs != nil {
		t.Fatalf("no commits: %+v, %v", msgs, err)
	}
	write(t, root, "a.txt", "1\n")
	commitAll(t, root, "base")
	base := strings.TrimSpace(git(t, root, "rev-parse", "HEAD"))
	write(t, root, "a.txt", "2\n")
	commitAll(t, root, "second\n\nwith a body line")
	git(t, root, "checkout", "-q", "-b", "side", base)
	write(t, root, "b.txt", "x\n")
	commitAll(t, root, "side commit")
	git(t, root, "checkout", "-q", "main")
	git(t, root, "merge", "-q", "--no-ff", "-m", "merge side into main", "side")

	msgs, err := MessageLog(root, base)
	if err != nil {
		t.Fatal(err)
	}
	// Every commit since the base, merge commits included, newest first.
	if len(msgs) != 3 {
		t.Fatalf("MessageLog = %+v", msgs)
	}
	var bodies, hashes []string
	merged := false
	for _, m := range msgs {
		bodies = append(bodies, m.Body)
		hashes = append(hashes, m.Hash)
		if strings.HasPrefix(m.Body, "merge side") {
			merged = true
		}
	}
	if !merged {
		t.Errorf("the merge commit is missing: %+v", msgs)
	}
	if !strings.Contains(strings.Join(bodies, "\n"), "with a body line") {
		t.Errorf("full bodies missing: %q", bodies)
	}
	for _, h := range hashes {
		if len(h) != 40 {
			t.Errorf("hash %q is not full length", h)
		}
	}
	// The base itself is not in base..HEAD.
	for _, h := range hashes {
		if h == base {
			t.Error("the base commit is in its own range")
		}
	}
}

func TestHistory(t *testing.T) {
	root := newRepo(t)
	if base, err := CommitBefore(root, time.Now()); err != nil || base != "" {
		t.Fatalf("no commits: %q, %v", base, err)
	}
	if cs, err := Log(root, ""); err != nil || cs != nil {
		t.Fatalf("no commits: %v, %v", cs, err)
	}
	write(t, root, "a.txt", "1\n2\n")
	write(t, root, "bin.dat", "\x00\x01")
	if err := os.Symlink("a.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root, "feat: one")
	first := git(t, root, "rev-parse", "HEAD")[:40]
	write(t, root, "a.txt", "1\n3\n4\n")
	write(t, root, "dir/b c.txt", "x")
	commitAll(t, root, "fix(a): two")

	files, err := TreeFiles(root, first, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{"a.txt": []byte("1\n2\n"), "bin.dat": []byte("\x00\x01")}
	if !reflect.DeepEqual(files, want) {
		t.Errorf("TreeFiles = %q", files)
	}
	var asked []string
	files, err = TreeFiles(root, first, func(p string) bool {
		asked = append(asked, p)
		return p == "a.txt"
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(files, map[string][]byte{"a.txt": []byte("1\n2\n")}) {
		t.Errorf("TreeFiles filtered = %q", files)
	}
	if !reflect.DeepEqual(asked, []string{"a.txt", "bin.dat"}) {
		t.Errorf("filter saw %q; want regular files only", asked)
	}
	if files, err = TreeFiles(root, first, func(string) bool { return false }); err != nil || len(files) != 0 {
		t.Errorf("TreeFiles none = %q, %v", files, err)
	}
	cs, err := Log(root, first)
	if err != nil {
		t.Fatal(err)
	}
	wantLog := []Commit{{Hash: cs[0].Hash, Subject: "fix(a): two", Files: []NumStat{
		{Path: "a.txt", Added: 2, Deleted: 1}, {Path: "dir/b c.txt", Added: 1}}}}
	if !reflect.DeepEqual(cs, wantLog) {
		t.Errorf("Log = %+v", cs)
	}
	all, err := Log(root, "")
	if err != nil || len(all) != 2 || !all[1].Files[1].Binary {
		t.Errorf("Log all = %+v, %v", all, err)
	}
	if base, err := CommitBefore(root, time.Now().Add(time.Hour)); err != nil || len(base) != 40 {
		t.Errorf("CommitBefore = %q, %v", base, err)
	}
}
