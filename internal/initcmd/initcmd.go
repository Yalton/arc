// Package initcmd implements 'arc init': the registry skeleton (optionally
// with --scan draft concepts), .arch/.gitignore, the rendered blocks and the
// pre-commit hook (SPEC.md, "arc init"). Every step is idempotent.
package initcmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

// Options selects optional init behaviour.
type Options struct {
	Scan        bool // propose draft concepts from the directory layout
	Claude      bool // add arc's hooks to .claude/settings.json
	Codex       bool // add arc's hooks to .codex/hooks.json
	Opencode    bool // install arc's plugin shim in .opencode/plugins/
	Antigravity bool // add arc's hooks to .gemini/hooks.json
	Beads       bool // set beads: true in a new registry (the repository uses beads)
	Dupl        bool // add the dupl clone check when the registry lacks it (clones.go)
	Jscpd       bool // add the jscpd clone check when the registry lacks it

	CI string // "github" or "gitea" ("none" or ""): write a CI workflow running arc gate (ci.go)
	// CIRunner is the gate job's runs-on label; "" uses the provider
	// default (ubuntu-latest on github, gate on gitea).
	CIRunner string
	// CIDetected marks CI as chosen by detection rather than requested: an
	// existing workflow arc does not manage is then a notice, not an error.
	CIDetected  bool
	ProjectType string // optional canonical .fleet.json project type (profiles.go)
}

// Result lists what Run did. Paths are repo-relative and slash-separated
// (a hooks directory outside the repository is reported absolute).
type Result struct {
	Detected []Finding `json:"detected"` // how each item was decided (Resolve); set by the caller
	Created  []string  `json:"created"`
	Updated  []string  `json:"updated"`
	Notices  []string  `json:"notices"`
}

func (r *Result) created(p string) { r.Created = append(r.Created, p) }
func (r *Result) updated(p string) { r.Updated = append(r.Updated, p) }
func (r *Result) notice(f string, args ...any) {
	r.Notices = append(r.Notices, fmt.Sprintf(f, args...))
}

// gitignorePath is the .arch/.gitignore location relative to root.
const gitignorePath = ".arch/.gitignore"

// Run initializes arc in the repository at root.
func Run(root string, opts Options) (*Result, error) {
	res := &Result{Detected: []Finding{}, Created: []string{}, Updated: []string{}, Notices: []string{}}
	if opts.CI == "none" {
		opts.CI = ""
	}
	if err := checkCI(opts.CI); err != nil {
		return res, err
	}
	if err := ensureFleetProfile(root, opts.ProjectType, res); err != nil {
		return res, err
	}
	reg, err := ensureRegistry(root, opts, res)
	if err != nil {
		return res, err
	}
	if reg, err = ensureCloneChecks(root, reg, missingChecks(reg, wantedClones(opts)), res); err != nil {
		return res, err
	}
	if err := ensureGitignore(root, res); err != nil {
		return res, err
	}
	if err := render(root, reg, res); err != nil {
		return res, err
	}
	if err := ensureHook(root, res); err != nil {
		return res, err
	}
	if opts.Claude {
		if err := ensureClaude(root, res); err != nil {
			return res, err
		}
	}
	if opts.Codex {
		if err := ensureCodex(root, res); err != nil {
			return res, err
		}
	}
	if opts.Opencode {
		if err := ensureOpencode(root, res); err != nil {
			return res, err
		}
	}
	if opts.Antigravity {
		if err := ensureAntigravity(root, res); err != nil {
			return res, err
		}
	}
	if opts.CI != "" {
		if rel, foreign := foreignCI(root, opts.CI); opts.CIDetected && foreign {
			res.notice("%s exists and is not managed by arc; CI left unchanged (move it aside and rerun, or add the arc gate steps by hand)", rel)
		} else if err := ensureCI(root, opts.CI, opts.CIRunner, res); err != nil {
			return res, err
		}
	}
	return res, nil
}

// ensureRegistry writes the skeleton if no registry exists and returns the
// parsed registry either way. An existing registry is never rewritten.
func ensureRegistry(root string, opts Options, res *Result) (*registry.Registry, error) {
	full := filepath.Join(root, filepath.FromSlash(registry.Path))
	if _, err := os.Stat(full); err == nil {
		res.notice("%s exists; left unchanged", registry.Path)
		if opts.Scan {
			res.notice("--scan ignored: %s exists", registry.Path)
		}
		reg, err := registry.Load(root)
		if err == nil && !reg.Beads && (opts.Beads || hasBeadsDir(root)) {
			res.notice("the repository uses beads but %s does not set it; add 'beads: true' so the agent snippet asks for the bead fields 'arc triage' checks, then run 'arc render'", registry.Path)
		}
		return reg, err
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var concepts []draft
	var dataDirs []string
	if opts.Scan {
		files, err := registry.RepoFiles(root)
		if err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		sr := scan(files, scanEnv{ignore: registry.DefaultIgnore, isScript: scriptDetector(root, files), lines: lineCounter(root), htmlEntry: htmlEntry(root)})
		concepts, dataDirs = sr.drafts, sr.dataDirs
		res.notice("--scan proposed %d draft concept(s); finish each with 'arc concept promote <id> --summary ... --reason ...'", len(concepts))
		if len(dataDirs) > 0 {
			res.notice("--scan proposed %d folder(s) holding no code as ignore entries: %s", len(dataDirs), strings.Join(dataDirs, ", "))
		}
		for _, h := range sr.hints {
			res.notice("%s", h)
		}
		if sr.rootFiles > 0 {
			res.notice("--scan left %d root-level file(s) unowned", sr.rootFiles)
		}
	}
	text := skeleton(systemName(root), concepts, dataDirs, opts.Beads)
	reg, err := registry.Parse([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("internal error: generated registry does not parse: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		return nil, err
	}
	res.created(registry.Path)
	return reg, nil
}

func systemName(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		// In a linked worktree the folder name is the branch, not the repo:
		// name the system after the main repository's folder.
		out, err := exec.Command("git", "-C", root, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
		if err == nil {
			common := filepath.Clean(strings.TrimSpace(string(out)))
			if filepath.Base(common) == ".git" {
				return filepath.Base(filepath.Dir(common))
			}
		}
	}
	return filepath.Base(root)
}

// ensureGitignore makes .arch/.gitignore contain a cache/ line.
func ensureGitignore(root string, res *Result) error {
	full := filepath.Join(root, filepath.FromSlash(gitignorePath))
	data, err := os.ReadFile(full)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.WriteFile(full, []byte("cache/\n"), 0o644); err != nil {
			return err
		}
		res.created(gitignorePath)
		return nil
	case err != nil:
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if l := strings.TrimSpace(line); l == "cache/" || l == "cache" || l == "/cache/" {
			return nil
		}
	}
	s := string(data)
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if err := os.WriteFile(full, []byte(s+"cache/\n"), 0o644); err != nil {
		return err
	}
	res.updated(gitignorePath)
	return nil
}

// render writes ARCHITECTURE.md and the agent snippets, classifying each
// changed file as created or updated.
func render(root string, reg *registry.Registry, res *Result) error {
	existed := map[string]bool{}
	for _, f := range append([]string{registry.ArchitectureFile}, registry.SnippetFiles...) {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			existed[f] = true
		}
	}
	changed, err := reg.Render(root)
	for _, f := range changed {
		if existed[f] {
			res.updated(f)
		} else {
			res.created(f)
		}
	}
	if err != nil {
		return fmt.Errorf("render: %w", err)
	}
	return nil
}

// relOrAbs reports p relative to root when it lies inside it.
func relOrAbs(root, p string) string {
	if rel, err := filepath.Rel(root, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return p
}

// gitTop returns the git top-level for root, or "" outside a repository.
func gitTop(root string) string {
	top, err := gitx.Root(root)
	if err != nil {
		return ""
	}
	return top
}
