package analyzer

import (
	"fmt"
	"path"
	"strings"

	"github.com/Yalton/arc/internal/imports"
	"github.com/Yalton/arc/internal/registry"
)

func init() { MustRegister(untestedAnalyzer{}) }

type untestedAnalyzer struct{}

func (untestedAnalyzer) Meta() Meta {
	return Meta{
		ID:    "untested-components",
		Title: "Untested Components",

		Summary:     "Finds components with no tests.",
		Scope:       "component",
		DefaultMode: ModeWarn,
	}
}

func (untestedAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil {
		return nil, nil
	}
	hasCode := map[string]bool{}
	hasTest := map[string]bool{}
	stems := map[string][]string{}
	var testFiles []string

	// Test files count whatever the registry ignores: init's default ignore
	// globs hide them from placement, not from this audit.
	for _, f := range in.Files {
		if isTestFile(f) {
			testFiles = append(testFiles, f)
			continue
		}
		if in.Reg.IsIgnored(f) || !isCodeFile(f) {
			continue
		}
		c := in.Reg.Owner(f)
		if c == nil {
			continue
		}
		hasCode[c.ID] = true
		stem := strings.ToLower(strings.TrimSuffix(path.Base(f), path.Ext(f)))
		stems[stem] = append(stems[stem], c.ID)
		if strings.HasSuffix(f, ".rs") {
			if data, ok := readFile(in, f); ok && hasInlineRustTests(data) {
				hasTest[c.ID] = true
			}
		}
	}

	tt := newTestTargets(in, stems)
	for _, tf := range testFiles {
		for _, id := range tt.covered(tf) {
			hasTest[id] = true
		}
	}
	for _, c := range in.Reg.Concepts {
		if hasCode[c.ID] && !hasTest[c.ID] && declaredTests(in, c) {
			hasTest[c.ID] = true
		}
	}
	if untestedLeft(hasCode, hasTest) {
		if err := markImportedByTests(in, testFiles, hasTest); err != nil {
			return nil, err
		}
	}
	if untestedLeft(hasCode, hasTest) {
		markRoutesHitByTests(in, testFiles, hasTest)
	}

	var out []Finding
	for _, c := range in.Reg.Concepts {
		if !hasCode[c.ID] || hasTest[c.ID] {
			continue
		}
		out = append(out, Finding{
			Code:      "AUDIT-UNTESTED-COMPONENTS",
			Component: c.ID,
			Path:      c.ID,
			Message:   fmt.Sprintf("component %q has code files but 0 test files or test references (if its tests live elsewhere, list them under the concept's tests:)", c.ID),
		})
	}
	return out, nil
}

func untestedLeft(hasCode, hasTest map[string]bool) bool {
	for id := range hasCode {
		if !hasTest[id] {
			return true
		}
	}
	return false
}

// declaredTests reports whether any file matches the concept's tests globs:
// the registry's explicit mapping for tests arc cannot link by itself.
func declaredTests(in Input, c registry.Concept) bool {
	if len(c.Tests) == 0 {
		return false
	}
	for _, f := range in.Files {
		if matchAnyGlob(c.Tests, f) {
			return true
		}
	}
	return false
}

// markImportedByTests credits the components test files import, resolved
// the way the graph audits resolve imports (a C# using reaches the
// directories that declare the namespace). Go test files are left to the
// owner and import-line checks, which already cover them without go list.
func markImportedByTests(in Input, testFiles []string, hasTest map[string]bool) error {
	var code []string
	for _, f := range testFiles {
		if isCodeFile(f) && path.Ext(f) != ".go" {
			code = append(code, f)
		}
	}
	if len(code) == 0 {
		return nil
	}
	read := in.ReadFile
	if read == nil {
		read = defaultReadFile(in.Root)
	}
	imps, err := imports.ImportsWith(in.Root, code, imports.ReadFunc(read))
	if err != nil {
		return err
	}
	for _, f := range code {
		for _, imp := range imps[f] {
			if imp.Path == "" {
				continue
			}
			if id := resolveConcept(in.Reg, imp.Path); id != "" {
				hasTest[id] = true
			}
		}
	}
	return nil
}

// markRoutesHitByTests credits the components whose declared HTTP routes a
// test file requests. Code files of every component are indexed, with
// route groups composed across files, so a test is charged to the most
// specific route it hits. Navigations (page.goto, cy.visit) are matched
// against the frontend's page routes instead (arc-cj2).
func markRoutesHitByTests(in Input, testFiles []string, hasTest map[string]bool) {
	var tests []string
	for _, f := range testFiles {
		if routeExts[strings.ToLower(path.Ext(f))] {
			tests = append(tests, f)
		}
	}
	if len(tests) == 0 {
		return
	}
	idx, groups := newRouteIndex(), newGroupComposer()
	for _, f := range in.Files {
		if isTestFile(f) || in.Reg.IsIgnored(f) || !routeExts[strings.ToLower(path.Ext(f))] {
			continue
		}
		c := in.Reg.Owner(f)
		if c == nil {
			continue
		}
		if data, ok := readFile(in, f); ok {
			idx.addFile(c.ID, data)
			groups.addFile(c.ID, data)
		}
	}
	groups.compose(idx)
	b := newRequestBuilder()
	var bodies [][]byte
	for _, f := range tests {
		if data, ok := readFile(in, f); ok {
			b.learn(data)
			bodies = append(bodies, data)
		}
	}
	pages := pageIndex(in)
	for _, data := range bodies {
		for _, id := range idx.covered(data, b) {
			hasTest[id] = true
		}
		for _, id := range pages.match(navigations(data, b)) {
			hasTest[id] = true
		}
	}
}
