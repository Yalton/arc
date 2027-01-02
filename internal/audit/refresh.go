package audit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/imports"
	"github.com/Yalton/arc/internal/registry"
)

// RefreshStaged brings the two generated blocks, the registry view in
// ARCHITECTURE.md and the system's LikeC4 map, up to date in the index, so
// the commit being made carries the copy its own staged registry and code
// produce. It returns the files it changed. File contents come from the
// index and only the text between arc's markers is replaced: unstaged work
// is neither used nor staged. The working copy gets the same block unless
// its block already differs from the staged one (a render of unstaged
// registry edits). Files that are untracked or have no markers are not
// arc's and are left alone. An unreadable staged registry is an error;
// an invalid one is left to the gate's registry check. The second result
// says, one line each, what was left old and why (arc-i29).
func RefreshStaged(root string) (changed, notes []string, err error) {
	idx := gitx.NewIndexReader(root)
	defer idx.Close()
	data, ok, err := idx.File(registry.Path)
	if err != nil || !ok {
		return nil, nil, err
	}
	reg, err := registry.Parse(data)
	if err != nil {
		return nil, nil, fmt.Errorf("staged %s: %w", registry.Path, err)
	}
	files, err := gitx.TrackedFiles(root)
	if err != nil {
		return nil, nil, err
	}
	// Do not publish a mistake. The gate judges the working tree, untracked
	// files included, so it may still pass this commit: say what was skipped.
	if errs := reg.Validate(files); len(errs) > 0 {
		return nil, []string{fmt.Sprintf("generated files not refreshed: the staged registry does not match the tracked files: %v", errs[0])}, nil
	}

	refresh := func(path, doc, old, block string) error {
		if old == "" || old == block {
			return nil
		}
		if err := gitx.StageContent(root, path, []byte(strings.Replace(doc, old, block, 1))); err != nil {
			return err
		}
		changed = append(changed, path)
		work, ok, err := imports.WorkingTree(root)(path)
		if err != nil || !ok {
			return err
		}
		if !strings.Contains(string(work), old) {
			if !strings.Contains(string(work), block) {
				notes = append(notes, path+": the working copy keeps its own generated block, which differs from the committed one; 'arc render' and 'arc sync' rewrite it")
			}
			return nil
		}
		return os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte(strings.Replace(string(work), old, block, 1)), 0o644)
	}

	doc, _, err := idx.File(registry.ArchitectureFile)
	if err != nil {
		return nil, notes, err
	}
	old := between(string(doc), registry.BeginMarker, registry.EndMarker)
	block := registry.BeginMarker + "\n" + reg.RenderArchitecture() + registry.EndMarker
	if err := refresh(registry.ArchitectureFile, string(doc), old, block); err != nil {
		return changed, notes, err
	}

	res, src := resolveLikeC4(root, reg, files, idx.File)
	if res.Kind != ResolveMarked {
		return changed, notes, nil
	}
	g, err := importGraph(root, reg, files, idx.File)
	if err != nil {
		return changed, notes, err
	}
	err = refresh(res.Path, src, ExtractGeneratedLikeC4(src), RenderLikeC4(reg, g))
	return changed, notes, err
}

// between returns the text of doc from begin through end, "" without both.
func between(doc, begin, end string) string {
	bi, ei := strings.Index(doc, begin), strings.Index(doc, end)
	if bi < 0 || ei <= bi {
		return ""
	}
	return doc[bi : ei+len(end)]
}
