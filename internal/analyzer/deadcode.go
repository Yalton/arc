package analyzer

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/Yalton/arc/internal/imports"
)

func init() { MustRegister(deadCodeAnalyzer{}) }

type deadCodeAnalyzer struct{}

func (deadCodeAnalyzer) Meta() Meta {
	return Meta{
		ID:    "dead-code",
		Title: "Dead / Unreferenced Components",

		Summary: "Finds components nothing imports and that import nothing.",

		Codes:        []string{"AUDIT-DEAD"},
		Scope:        "component",
		DefaultMode:  ModeBlock,
		BaseCompared: true,
	}
}

func (deadCodeAnalyzer) Run(in Input) ([]Finding, error) {
	g, err := buildComponentGraph(in)
	if err != nil {
		return nil, err
	}
	if len(g.Concepts) < 2 {
		return nil, nil
	}
	var out []Finding
	runtime := in.Reg.RuntimeLinked()
	scripts := packageScripts(in)
	for _, c := range g.Concepts {
		// A component with no code arc can parse (assets, data, licenses)
		// cannot import anything, so it is not judged.
		if !hasSource(g.CompFiles[c.ID]) || g.FanIn[c.ID] > 0 || g.FanOut[c.ID] > 0 || runtime[c.ID] || c.Kind != "" || isEntryPointConcept(c.ID) {
			continue
		}
		// A script with a shebang line is run directly (cron, shell, by
		// hand), as is a file a package.json script runs, so nothing
		// importing it is expected (arc-jt6, arc-8qb).
		if runDirectly(in, g.CompFiles[c.ID], scripts) {
			continue
		}
		// Metric is constant: a dead component is judged by presence, so
		// adding files to one already dead at the base is not a new or
		// worse finding (arc-dtb). The file count stays in the message.
		out = append(out, Finding{
			Code:      "AUDIT-DEAD",
			Component: c.ID,
			Path:      c.ID,
			Metric:    1,
			Message:   fmt.Sprintf("unreferenced component %q (%d files) has 0 inbound and 0 outbound concept imports; if it reaches another component at runtime (HTTP, D-Bus, cron), declare that with talks_to on concept %q, otherwise wire it in or delete it", c.ID, len(g.CompFiles[c.ID]), c.ID),
		})
	}
	return out, nil
}

func isEntryPointConcept(id string) bool {
	switch strings.ToLower(id) {
	case "cli", "cmd", "main", "app", "entry", "entrypoint", "bin", "server", "api":
		return true
	}
	return false
}

// hasShebang reports whether any of files is source arc parses that starts
// with "#!".
func hasShebang(in Input, files []string) bool {
	for _, f := range files {
		if !imports.Parses(f) {
			continue
		}
		if data, ok := readFile(in, f); ok && bytes.HasPrefix(data, []byte("#!")) {
			return true
		}
	}
	return false
}

// hasSource reports whether any of files is code arc reads imports from.
func hasSource(files []string) bool {
	for _, f := range files {
		if imports.Parses(f) {
			return true
		}
	}
	return false
}

// packageScripts returns the files package.json scripts run (arc-8qb).
func packageScripts(in Input) map[string]bool {
	read := in.ReadFile
	if read == nil {
		read = defaultReadFile(in.Root)
	}
	return imports.PackageScriptFiles(in.Files, imports.ReadFunc(read))
}

// runDirectly reports whether files hold a script run directly: one that
// starts with a shebang line, or one a package.json script runs (in
// scripts, from packageScripts).
func runDirectly(in Input, files []string, scripts map[string]bool) bool {
	for _, f := range files {
		if scripts[f] {
			return true
		}
	}
	return hasShebang(in, files)
}
