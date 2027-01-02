package gate

import (
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/rules"
)

// dropMoved removes the violations a renamed file already had at its old
// path. The change set reports a rename as a new file with every line added,
// so without this a commit that only moves code fails on lines it did not
// write (arc-bdo). The same rules judge the old version at the old path, and
// each violation found there excuses one with the same rule and line text:
// an edited line, one more copy of an old line, and a line that only the new
// path forbids are still reported.
func dropMoved(ctx *Context, changes *gitx.ChangeSet, vs []rules.Violation, pack []rules.Rule, opts rules.EvalOptions) []rules.Violation {
	if len(vs) == 0 || ctx.All || ctx.BaseRev == "" {
		return vs
	}
	type key struct{ path, rule, text string } // path is the new one
	excused := map[key]int{}
	lines := map[string]map[int]string{} // new path -> its lines by number
	for _, fc := range changes.Files {
		if fc.OldPath == "" {
			continue
		}
		data, ok, err := gitx.FileAt(ctx.Root, ctx.BaseRev, fc.OldPath)
		if err != nil || !ok {
			continue // nothing to compare with: every line stays judged
		}
		lines[fc.Path] = lineTexts(fc.Added)
		old := gitx.FileChange{Path: fc.OldPath, Status: gitx.Added, Added: gitx.ContentLines(data)}
		oldLines := lineTexts(old.Added)
		oldOpts := opts
		oldOpts.Changes = &gitx.ChangeSet{Files: []gitx.FileChange{old}}
		oldOpts.RunExternals = false // linters read the disk, not the old version
		oldOpts.ReadFile = func(path string) ([]byte, bool, error) {
			return gitx.FileAt(ctx.Root, ctx.BaseRev, path)
		}
		for _, v := range rules.Evaluate(pack, oldOpts) {
			excused[key{fc.Path, v.RuleID, oldLines[v.Line]}]++
		}
	}
	if len(excused) == 0 {
		return vs
	}
	var out []rules.Violation
	for _, v := range vs {
		k := key{v.Path, v.RuleID, lines[v.Path][v.Line]}
		if excused[k] > 0 {
			excused[k]--
			continue
		}
		out = append(out, v)
	}
	return out
}

func lineTexts(ls []gitx.Line) map[int]string {
	m := make(map[int]string, len(ls))
	for _, l := range ls {
		m[l.Num] = l.Text
	}
	return m
}
