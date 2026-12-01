package symbols

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FunctionSpan records the start/end line span of a function or method in any
// language supported by Universal Ctags (120+ languages).
type FunctionSpan struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Scope     string `json:"scope,omitempty"`
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Lines     int    `json:"lines"`
}

var (
	ctagsOnce sync.Once
	ctagsBin  string
)

// UniversalCtagsBin returns the path to Universal Ctags if installed and
// supporting JSON output, else "".
func UniversalCtagsBin() string {
	ctagsOnce.Do(func() {
		bin, err := exec.LookPath("ctags")
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, bin, "--version").CombinedOutput()
		if err != nil {
			return
		}
		if strings.Contains(string(out), "Universal Ctags") {
			ctagsBin = bin
		}
	})
	return ctagsBin
}

type ctagEntry struct {
	Type  string `json:"_type"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Line  int    `json:"line"`
	End   int    `json:"end"`
	Scope string `json:"scope"`
}

// CtagsFunctionSpans runs Universal Ctags JSON mode on a single file's content
// (staged or working tree) to extract function/method line spans across 120+
// languages in <30ms. Returns (nil, false) when Universal Ctags is unavailable.
func CtagsFunctionSpans(relPath string, data []byte) ([]FunctionSpan, bool) {
	bin := UniversalCtagsBin()
	if bin == "" {
		return nil, false
	}
	ext := filepath.Ext(relPath)
	tmpDir, err := os.MkdirTemp("", "arc-ctags-*")
	if err != nil {
		return nil, false
	}
	defer os.RemoveAll(tmpDir)

	tmpFile := filepath.Join(tmpDir, "source"+ext)
	if err := os.WriteFile(tmpFile, data, 0o600); err != nil {
		return nil, false
	}

	entries, ok := runCtagsJSON(bin, []string{tmpFile})
	if !ok {
		return nil, false
	}
	var out []FunctionSpan
	for _, e := range entries {
		if !isFuncKind(e.Kind) || e.Line <= 0 || e.End < e.Line {
			continue
		}
		name := e.Name
		if e.Scope != "" {
			name = e.Scope + "." + name
		}
		out = append(out, FunctionSpan{
			Name:      name,
			Kind:      e.Kind,
			Scope:     e.Scope,
			File:      relPath,
			StartLine: e.Line,
			EndLine:   e.End,
			Lines:     e.End - e.Line + 1,
		})
	}
	return out, true
}

// CtagsSymbols extracts symbols for files under root using Universal Ctags when
// available, falling back cleanly to the built-in language extractors when
// ctags is absent or yields nothing for a file.
func CtagsSymbols(root string, files []string) (map[string][]Symbol, error) {
	// Always start with built-in extractors for languages we have rich parsers for,
	// then supplement any unsupported language files via Universal Ctags.
	out, err := Symbols(root, files)
	if err != nil {
		return nil, err
	}
	bin := UniversalCtagsBin()
	if bin == "" {
		return out, nil
	}
	var extraAbs []string
	absToRel := map[string]string{}
	for _, f := range files {
		if _, already := out[f]; already {
			continue
		}
		if extractor(f) != nil {
			continue // built-in parser handled it (even if 0 symbols)
		}
		abs := filepath.Join(root, filepath.FromSlash(f))
		fi, err := os.Lstat(abs)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		extraAbs = append(extraAbs, abs)
		absToRel[abs] = f
	}
	if len(extraAbs) == 0 {
		return out, nil
	}
	entries, ok := runCtagsJSON(bin, extraAbs)
	if !ok {
		return out, nil
	}
	for _, e := range entries {
		rel, ok := absToRel[e.Path]
		if !ok || e.Name == "" || e.Line <= 0 {
			continue
		}
		k := mapCtagKind(e.Kind)
		if k == "" {
			continue
		}
		name := e.Name
		if e.Scope != "" && k == KindMethod {
			name = e.Scope + "." + name
		}
		out[rel] = append(out[rel], Symbol{
			Name: name,
			Kind: k,
			File: rel,
			Line: e.Line,
		})
	}
	for _, rel := range absToRel {
		if len(out[rel]) > 0 {
			Sort(out[rel])
		}
	}
	return out, nil
}

func runCtagsJSON(bin string, paths []string) ([]ctagEntry, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := append([]string{"--output-format=json", "--fields=+neK", "--sort=no", "-o", "-"}, paths...)
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, false
	}
	var out []ctagEntry
	sc := bufio.NewScanner(&stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var e ctagEntry
		if json.Unmarshal(line, &e) == nil && e.Type == "tag" {
			out = append(out, e)
		}
	}
	return out, true
}

func isFuncKind(kind string) bool {
	switch strings.ToLower(kind) {
	case "function", "func", "method", "member", "subroutine", "procedure":
		return true
	}
	return false
}

func mapCtagKind(kind string) string {
	switch strings.ToLower(kind) {
	case "function", "func", "subroutine":
		return KindFunc
	case "method":
		return KindMethod
	case "class":
		return KindClass
	case "interface", "trait", "protocol":
		return KindInterface
	case "struct", "enum", "type", "typedef", "union", "record":
		return KindType
	case "constant", "const", "macro":
		return KindConst
	}
	return ""
}
