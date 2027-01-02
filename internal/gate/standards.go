package gate

import (
	"fmt"
	"path"
	"strings"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/rules"
	"github.com/Yalton/arc/internal/symbols"
)

// checkStandards runs Arc v0.2's polyglot built-in starter packs (scoped by
// deterministic 'arc detect' stack tags including .fleet.json types) plus
// duplicate exported interface detection on newly added files.
func checkStandards(ctx *Context) ([]Finding, error) {
	if ctx.Changes == nil {
		return nil, nil
	}
	prof := rules.DetectStack(ctx.Root)
	skipHardcode := hasTag(prof.Tags, "type:infrastructure", "type:knowledge")

	var activePacks []rules.Rule
	for _, r := range rules.BuiltInPacks() {
		if skipHardcode && (r.ID == "base:hardcoded-ip" || r.ID == "base:hardcoded-host-path") {
			continue
		}
		activePacks = append(activePacks, r)
	}

	// Filter out registry-ignored files from the change set before rule evaluation.
	filtered := &gitx.ChangeSet{}
	var addedSource []string
	for _, fc := range ctx.Changes.Files {
		if ctx.Reg != nil && ctx.Reg.IsIgnored(fc.Path) || registry.IsNotSource(fc.Path) {
			continue
		}
		filtered.Files = append(filtered.Files, fc)
		if fc.Status == gitx.Added && isCodeFile(fc.Path) && !isTestPath(fc.Path) {
			addedSource = append(addedSource, fc.Path)
		}
	}

	opts := rules.EvalOptions{
		Root:         ctx.Root,
		Changes:      filtered,
		AllFiles:     ctx.Files,
		ActiveTags:   prof.Tags,
		Approved:     ctx.Approved,
		RunExternals: false, // fast built-in pattern/import checks in <50ms; external linters opt-in via policy
		ReadFile:     ctx.ReadFile,
	}
	vs := dropMoved(ctx, filtered, rules.Evaluate(activePacks, opts), activePacks, opts)

	var out []Finding
	for _, v := range vs {
		sev := Error
		if v.Severity == "warning" {
			sev = Warning
		}
		out = append(out, Finding{
			Severity: sev,
			Path:     v.Path,
			Line:     v.Line,
			Entry:    v.RuleID,
			Message:  v.Message,
		})
	}

	if len(addedSource) > 0 && len(ctx.Files) > 0 {
		out = append(out, checkDuplicateInterfaces(ctx, addedSource)...)
	}
	if ctx.All && !ctx.rawFindings {
		out = applyFileCountBaseline(ctx, out, func(fb FileBaseline) int { return fb.Violations })
	}
	return out, nil
}

func checkDuplicateInterfaces(ctx *Context, added []string) []Finding {
	addedSet := map[string]bool{}
	for _, f := range added {
		addedSet[f] = true
	}
	var existingFiles []string
	for _, f := range ctx.Files {
		if addedSet[f] {
			continue
		}
		if ctx.Reg != nil && ctx.Reg.IsIgnored(f) {
			continue
		}
		if isCodeFile(f) && !isTestPath(f) {
			existingFiles = append(existingFiles, f)
		}
	}
	if len(existingFiles) == 0 {
		return nil
	}
	existingSyms, err := symbols.Symbols(ctx.Root, existingFiles)
	if err != nil {
		return nil
	}
	existingIfaces := map[string]symbols.Symbol{}
	for _, list := range existingSyms {
		for _, s := range list {
			if isInterfaceSymbol(s) {
				if _, ok := existingIfaces[s.Name]; !ok {
					existingIfaces[s.Name] = s
				}
			}
		}
	}
	if len(existingIfaces) == 0 {
		return nil
	}

	addedSyms, err := symbols.Symbols(ctx.Root, added)
	if err != nil {
		return nil
	}
	var out []Finding
	for _, f := range added {
		for _, s := range addedSyms[f] {
			if !isInterfaceSymbol(s) {
				continue
			}
			if prev, dup := existingIfaces[s.Name]; dup {
				out = append(out, Finding{
					Severity: Error,
					Path:     f,
					Line:     s.Line,
					Entry:    "standards:duplicate-interface",
					Message:  fmt.Sprintf("new file duplicates existing interface %q (already defined at %s:%d); extend or implement the existing interface instead", s.Name, prev.File, prev.Line),
				})
			}
		}
	}
	return out
}

func isInterfaceSymbol(s symbols.Symbol) bool {
	if s.Kind == symbols.KindInterface {
		return true
	}
	if s.Kind == symbols.KindType && len(s.Name) >= 2 && s.Name[0] == 'I' && s.Name[1] >= 'A' && s.Name[1] <= 'Z' && !strings.Contains(s.Name, ".") {
		return true
	}
	return false
}

func isCodeFile(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts", ".cs", ".gd", ".rs":
		return true
	}
	return false
}

func isTestPath(p string) bool {
	base := path.Base(p)
	lower := strings.ToLower(p)
	return strings.HasSuffix(base, "_test.go") ||
		strings.HasPrefix(base, "test_") ||
		strings.HasSuffix(base, "_test.py") ||
		strings.HasSuffix(base, "_test.gd") ||
		strings.Contains(lower, ".test.") ||
		strings.Contains(lower, ".spec.") ||
		strings.HasSuffix(base, "Test.cs") ||
		strings.HasSuffix(base, "Tests.cs") ||
		strings.Contains("/"+lower, "/testdata/") ||
		strings.Contains("/"+lower, "/__tests__/")
}

func hasTag(tags []string, wants ...string) bool {
	for _, t := range tags {
		for _, w := range wants {
			if strings.EqualFold(t, w) {
				return true
			}
		}
	}
	return false
}
