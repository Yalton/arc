package gate

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/symbols"
)

var (
	// Private RFC1918 IPv4 literals (excluding loopback 127.0.0.1 and 0.0.0.0).
	reHardcodedIP = regexp.MustCompile(`\b(?:192\.168\.\d{1,3}\.\d{1,3}|10\.\d{1,3}\.\d{1,3}\.\d{1,3}|172\.(?:1[6-9]|2\d|3[0-1])\.\d{1,3}\.\d{1,3})\b`)
	// Hardcoded personal/host absolute filesystem paths.
	reHardcodedHostPath = regexp.MustCompile(`(?:/home/[A-Za-z0-9._-]+/|/Users/[A-Za-z0-9._-]+/|[A-Za-z]:\\Users\\[A-Za-z0-9._-]+\\)`)
	// Hardcoded LLM model identifiers (callers should use role-based routing / config).
	reHardcodedModel = regexp.MustCompile(`\b(?:claude-(?:3|3\.5|3-5|3-7|sonnet|opus|haiku)-[A-Za-z0-9._-]+|gpt-(?:4o|4-turbo|4\.1|5)[A-Za-z0-9._-]*|gemini-(?:1\.5|2\.0|2\.5|3)-[A-Za-z0-9._-]+|qwen2\.5-[A-Za-z0-9._-]+|llama-3(?:\.\d)?-[A-Za-z0-9._-]+)\b`)
)

// checkStandards enforces fast (<1s) built-in portability and interface
// deduplication standards on the change set, scoped by .fleet.json project types:
//   - blocks hardcoded private LAN IPs, host user paths, and LLM model strings
//     (skipped for infrastructure/knowledge repos, test files, and lines with 'arc:allow')
//   - blocks newly added files that duplicate an existing exported interface symbol
func checkStandards(ctx *Context) ([]Finding, error) {
	if ctx.Changes == nil {
		return nil, nil
	}
	types := readFleetTypes(ctx.Root)
	skipHardcode := hasAnyType(types, "infrastructure", "knowledge")

	var out []Finding
	var addedSource []string

	for _, fc := range ctx.Changes.Files {
		if ctx.Reg != nil && ctx.Reg.IsIgnored(fc.Path) {
			continue
		}
		if fc.Status == gitx.Added && isCodeFile(fc.Path) && !isTestPath(fc.Path) {
			addedSource = append(addedSource, fc.Path)
		}
		if skipHardcode || !isCodeFile(fc.Path) || isTestPath(fc.Path) {
			continue
		}
		for _, ln := range fc.Added {
			if strings.Contains(ln.Text, "arc:allow") || isCommentOnlyLine(ln.Text) {
				continue
			}
			if m := reHardcodedIP.FindString(ln.Text); m != "" {
				out = append(out, Finding{
					Severity: Error,
					Path:     fc.Path,
					Line:     ln.Num,
					Entry:    "standards:hardcoded-ip",
					Message:  fmt.Sprintf("hardcoded private IP %q; read endpoints from config or environment (or add 'arc:allow' if intentional)", m),
				})
			}
			if m := reHardcodedHostPath.FindString(ln.Text); m != "" {
				out = append(out, Finding{
					Severity: Error,
					Path:     fc.Path,
					Line:     ln.Num,
					Entry:    "standards:hardcoded-path",
					Message:  fmt.Sprintf("hardcoded host path %q; use relative paths, config, or os.UserHomeDir() (or add 'arc:allow')", m),
				})
			}
			if m := reHardcodedModel.FindString(ln.Text); m != "" {
				out = append(out, Finding{
					Severity: Error,
					Path:     fc.Path,
					Line:     ln.Num,
					Entry:    "standards:hardcoded-model",
					Message:  fmt.Sprintf("hardcoded model string %q; request a role or read the model name from config", m),
				})
			}
		}
	}

	// Check newly added source files for duplicate exported interface symbols.
	if len(addedSource) > 0 && len(ctx.Files) > 0 {
		out = append(out, checkDuplicateInterfaces(ctx, addedSource)...)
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
	// Index existing interface symbols by name -> first Symbol.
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
	// Convention in C#/TS/Go: exported type named IFoo (I + uppercase letter).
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

func isCommentOnlyLine(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "/*") || strings.HasPrefix(t, "*")
}

func readFleetTypes(root string) []string {
	if root == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(root, ".fleet.json"))
	if err != nil {
		return nil
	}
	var raw struct {
		Type  string   `json:"type"`
		Types []string `json:"types"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	if len(raw.Types) > 0 {
		return raw.Types
	}
	if raw.Type != "" {
		return []string{raw.Type}
	}
	return nil
}

func hasAnyType(types []string, targets ...string) bool {
	for _, t := range types {
		for _, want := range targets {
			if strings.EqualFold(t, want) {
				return true
			}
		}
	}
	return false
}
