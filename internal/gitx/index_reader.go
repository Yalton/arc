package gitx

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// IndexReader reads staged (index) file contents in bulk: one `git ls-files
// -s` lists the index, and one long-lived `git cat-file --batch` serves the
// blobs. Reading each file with its own git processes made a staged gate over
// a 10,000-file repository take hours (arc-tv8); IndexReader costs two
// processes for the whole run. Safe for concurrent use. Call Close when done.
type IndexReader struct {
	root string

	listOnce sync.Once
	objects  map[string]string // path -> blob id, regular stage-0 entries only
	listErr  error

	mu    sync.Mutex
	cmd   *exec.Cmd
	in    io.WriteCloser
	out   *bufio.Reader
	start error
}

// NewIndexReader returns a reader for root's index. Nothing runs until the
// first File call.
func NewIndexReader(root string) *IndexReader {
	return &IndexReader{root: root}
}

// File returns the staged content of a regular file, and false for anything
// else (symlink, submodule, unmerged, not in the index).
func (r *IndexReader) File(path string) ([]byte, bool, error) {
	r.listOnce.Do(r.list)
	if r.listErr != nil {
		return nil, false, r.listErr
	}
	obj, ok := r.objects[path]
	if !ok {
		return nil, false, nil
	}
	data, err := r.blob(obj)
	if err != nil {
		return nil, false, fmt.Errorf("git cat-file: %s: %w", path, err)
	}
	return data, true, nil
}

// Files returns the sorted paths of the regular files in the index.
func (r *IndexReader) Files() ([]string, error) {
	r.listOnce.Do(r.list)
	if r.listErr != nil {
		return nil, r.listErr
	}
	paths := make([]string, 0, len(r.objects))
	for p := range r.objects {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths, nil
}

func (r *IndexReader) list() {
	out, err := run(r.root, nil, "ls-files", "-s", "-z")
	if err != nil {
		r.listErr = err
		return
	}
	r.objects = map[string]string{}
	for _, e := range splitZ(out) {
		// "<mode> <object> <stage>\t<path>"
		meta, path, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta)
		if !ok || len(f) != 3 || f[2] != "0" || (f[0] != "100644" && f[0] != "100755") {
			continue
		}
		r.objects[path] = f[1]
	}
}

// blob returns the content of object id through the shared cat-file process.
func (r *IndexReader) blob(id string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil && r.start == nil {
		r.start = r.startBatch()
	}
	if r.start != nil {
		return nil, r.start
	}
	if _, err := io.WriteString(r.in, id+"\n"); err != nil {
		return nil, err
	}
	// "<object> <type> <size>\n<content>\n", or "<object> missing\n"
	header, err := r.out.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(header)
	if len(f) != 3 {
		return nil, fmt.Errorf("unexpected header %q", strings.TrimSpace(header))
	}
	size, err := strconv.Atoi(f[2])
	if err != nil {
		return nil, fmt.Errorf("unexpected header %q", strings.TrimSpace(header))
	}
	data := make([]byte, size+1) // content plus trailing newline
	if _, err := io.ReadFull(r.out, data); err != nil {
		return nil, err
	}
	return data[:size], nil
}

func (r *IndexReader) startBatch() error {
	cmd := exec.Command("git", "-C", r.root, "cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("git cat-file --batch: %w", err)
	}
	r.cmd, r.in, r.out = cmd, in, bufio.NewReaderSize(out, 64*1024)
	return nil
}

// Close stops the cat-file process, if one was started.
func (r *IndexReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil {
		return nil
	}
	_ = r.in.Close()
	err := r.cmd.Wait()
	r.cmd = nil
	r.start = fmt.Errorf("index reader closed")
	return err
}

// StageContent replaces the staged content of path, a file already in the
// index, with data. Its mode and the working tree stay as they are.
func StageContent(root, path string, data []byte) error {
	entry, err := run(root, nil, "ls-files", "-s", "-z", "--", ":(top,literal)"+path)
	if err != nil {
		return err
	}
	mode, _, ok := strings.Cut(string(entry), " ")
	if !ok {
		return fmt.Errorf("stage %s: not in the index", path)
	}
	id, err := run(root, data, "hash-object", "-w", "--stdin")
	if err != nil {
		return err
	}
	_, err = run(root, nil, "update-index", "--cacheinfo", mode+","+strings.TrimSpace(string(id))+","+path)
	return err
}
