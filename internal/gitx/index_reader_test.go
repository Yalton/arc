package gitx

import (
	"os"
	"path/filepath"
	"testing"
)

// IndexReader serves the staged version of regular files, not the working
// tree, and reports symlinks, untracked and unknown paths as absent.
func TestIndexReader(t *testing.T) {
	root := newRepo(t)
	write(t, root, "a.txt", "committed\n")
	write(t, root, "dir/b.go", "package b\n")
	write(t, root, "empty.txt", "")
	if err := os.Symlink("a.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root, "init")
	write(t, root, "a.txt", "staged\n")
	git(t, root, "add", "a.txt")
	write(t, root, "a.txt", "working tree\n")
	write(t, root, "untracked.txt", "x\n")

	r := NewIndexReader(root)
	defer r.Close()
	for _, tc := range []struct {
		path, want string
		ok         bool
	}{
		{"a.txt", "staged\n", true},
		{"dir/b.go", "package b\n", true},
		{"empty.txt", "", true},
		{"link", "", false},
		{"untracked.txt", "", false},
		{"missing", "", false},
		{"a.txt", "staged\n", true}, // repeat reads reuse the batch process
	} {
		data, ok, err := r.File(tc.path)
		if err != nil {
			t.Fatalf("%s: %v", tc.path, err)
		}
		if ok != tc.ok || string(data) != tc.want {
			t.Errorf("%s = %q, %v; want %q, %v", tc.path, data, ok, tc.want, tc.ok)
		}
	}
	if err := r.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if _, _, err := r.File("a.txt"); err == nil {
		t.Error("read after Close succeeded")
	}
}
