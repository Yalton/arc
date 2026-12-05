package audit

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Yalton/arc/internal/registry"
)

// Resolution kinds reported by ResolveLikeC4.
const (
	ResolveNew       = "new"       // no existing candidate: write architecture/<system>.c4
	ResolveMarked    = "marked"    // an existing file carries arc's markers
	ResolveNamed     = "name"      // a file whose name matches case-insensitively
	ResolveSystemID  = "system-id" // a file declaring the same system element id
	ResolveAmbiguous = "ambiguous" // several candidates: arc writes nothing
)

const (
	likeC4ArchDir    = "architecture"
	likeC4DeclPatFmt = `(?im)^\s*%s\s*=\s*(system|container)\b`
)

// LikeC4Resolution says which .c4 file 'arc sync' and the gate's staleness
// check treat as the system's map (arc-p71).
type LikeC4Resolution struct {
	Path       string   // slash-separated, repo-relative; the file to write or judge
	Kind       string   // one of the Resolve* constants
	Candidates []string // every matching file when Kind is ResolveAmbiguous
	Default    string   // architecture/<system>.c4, what a repo with no map gets
}

// Skip reports whether arc must write nothing: the choice is ambiguous.
func (r LikeC4Resolution) Skip() bool { return r.Kind == ResolveAmbiguous }

// Notice is the stderr text explaining a skip or a redirect, "" when the
// default target was chosen.
func (r LikeC4Resolution) Notice() string {
	switch r.Kind {
	case ResolveAmbiguous:
		return fmt.Sprintf("several .c4 files could be this system's map (%s); arc will not guess and wrote nothing. Keep arc's markers in exactly one of them, or pass --out", strings.Join(r.Candidates, ", "))
	case ResolveNamed, ResolveSystemID, ResolveMarked:
		if r.Path != r.Default {
			return fmt.Sprintf("using existing %s as the system's map instead of %s (%s match)", r.Path, r.Default, r.Kind)
		}
	}
	return ""
}

// ResolveLikeC4 picks the file holding the system's map. A candidate is a
// .c4 file directly in architecture/ (other than _spec.c4) that (a) has
// arc's markers, (b) is named like architecture/<system>.c4 ignoring case,
// or (c) declares the system's element id (compared ignoring case) as a
// system, or as a container inside an extend block. Files with markers win
// over the others; with no marked file one candidate is used (WriteLikeC4
// then leaves it alone if it is hand-written); two or more candidates of
// the same rank are ambiguous.
func ResolveLikeC4(root string, reg *registry.Registry) LikeC4Resolution {
	name := strings.TrimSpace(reg.System.Name)
	if name == "" {
		name = filepath.Base(root)
	}
	def := likeC4ArchDir + "/" + name + ".c4"
	entries, err := os.ReadDir(filepath.Join(root, likeC4ArchDir))
	if err != nil {
		return LikeC4Resolution{Path: def, Default: def, Kind: ResolveNew}
	}
	declRe := regexp.MustCompile(fmt.Sprintf(likeC4DeclPatFmt, regexp.QuoteMeta(c4Ident(name))))
	var marked, others []string
	kinds := map[string]string{}
	for _, e := range entries {
		fn := e.Name()
		if e.IsDir() || !strings.HasSuffix(fn, ".c4") || fn == LikeC4SpecFile {
			continue
		}
		rel := likeC4ArchDir + "/" + fn
		src, err := os.ReadFile(filepath.Join(root, likeC4ArchDir, fn))
		if err != nil {
			continue
		}
		switch {
		case ExtractGeneratedLikeC4(string(src)) != "":
			marked = append(marked, rel)
			kinds[rel] = ResolveMarked
		case strings.EqualFold(fn, name+".c4"):
			others = append(others, rel)
			kinds[rel] = ResolveNamed
		case declRe.Match(src):
			others = append(others, rel)
			kinds[rel] = ResolveSystemID
		}
	}
	pool := marked
	if len(pool) == 0 {
		pool = others
	}
	switch len(pool) {
	case 0:
		return LikeC4Resolution{Path: def, Default: def, Kind: ResolveNew}
	case 1:
		return LikeC4Resolution{Path: pool[0], Default: def, Kind: kinds[pool[0]]}
	}
	return LikeC4Resolution{Path: def, Default: def, Kind: ResolveAmbiguous, Candidates: pool}
}
