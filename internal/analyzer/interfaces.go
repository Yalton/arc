package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func init() { MustRegister(interfacesAnalyzer{}) }

type interfacesAnalyzer struct{}

func (interfacesAnalyzer) Meta() Meta {
	return Meta{
		ID:    "undocumented-interfaces",
		Title: "Undocumented HTTP / CLI / MCP Interfaces",

		Summary:     "Finds HTTP routes, CLI commands and MCP tools missing from the docs.",
		Scope:       "file",
		DefaultMode: ModeBlock,
	}
}

var routeDeclRe = regexp.MustCompile(`(?:\.HandleFunc\s*\(\s*"([^"]+)"|\.Handle\s*\(\s*"([^"]+)"|@(?:app|router)\.(?:get|post|put|delete|patch)\s*\(\s*["']([^"']+)["']|\[Http(?:Get|Post|Put|Delete|Patch)\s*\(\s*"([^"]+)"\s*\])`)

func (interfacesAnalyzer) Run(in Input) ([]Finding, error) {
	if in.Reg == nil {
		return nil, nil
	}
	// Collect documented surface text from registry + architecture/*.c4 + SPEC.md + README.md.
	var docBuf strings.Builder
	for _, c := range in.Reg.Concepts {
		docBuf.WriteString(c.Summary + "\n" + strings.Join(c.Rules, "\n") + "\n")
	}
	for _, rel := range []string{"SPEC.md", "README.md", "ARCHITECTURE.md"} {
		if data, err := os.ReadFile(filepath.Join(in.Root, rel)); err == nil {
			docBuf.Write(data)
			docBuf.WriteByte('\n')
		}
	}
	if matches, _ := filepath.Glob(filepath.Join(in.Root, "architecture", "*.c4")); len(matches) > 0 {
		for _, m := range matches {
			if data, err := os.ReadFile(m); err == nil {
				docBuf.Write(data)
				docBuf.WriteByte('\n')
			}
		}
	}
	docs := docBuf.String()
	if strings.TrimSpace(docs) == "" {
		return nil, nil
	}

	files := in.ChangedFiles
	if len(files) == 0 {
		files = in.Files
	}
	var out []Finding
	for _, f := range files {
		if in.Reg.IsIgnored(f) || isTestFile(f) || !isCodeFile(f) {
			continue
		}
		data, ok := readFile(in, f)
		if !ok {
			continue
		}
		compID := ""
		if c := in.Reg.Owner(f); c != nil {
			compID = c.ID
		}
		lines := strings.Split(string(data), "\n")
		for idx, ln := range lines {
			m := routeDeclRe.FindStringSubmatch(ln)
			if m == nil {
				continue
			}
			route := ""
			for _, g := range m[1:] {
				if g != "" {
					route = g
					break
				}
			}
			if route == "" || route == "/" || route == "/healthz" {
				continue
			}
			clean := strings.TrimRight(route, "/")
			if !strings.Contains(docs, clean) {
				out = append(out, Finding{
					Code:      "AUDIT-UNDOCUMENTED-INTERFACES",
					Component: compID,
					Path:      f,
					Line:      idx + 1,
					Message:   fmt.Sprintf("interface route %q is not documented in registry, SPEC.md, or architecture/*.c4", route),
				})
			}
		}
	}
	return out, nil
}
