// Package hook holds the harness-agnostic decisions behind 'arc hook'
// (SPEC.md, "arc hook"). Per-harness files translate payloads to an Event
// and a Decision back to the harness's response format.
package hook

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/Yalton/arc/internal/beads"
	"github.com/Yalton/arc/internal/brief"
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/server"
	"github.com/Yalton/arc/internal/symbols"
)

type Kind int

const (
	Other        Kind = iota // nothing for arc to do
	PreWrite                 // a tool is about to create or edit files
	PreShell                 // a shell command is about to execute
	PostShell                // a shell command finished
	SessionStart             // agent session starting (0-token silent policy sync)
)

// Event is a harness payload reduced to what arc needs.
type Event struct {
	Kind      Kind
	SessionID string
	Cwd       string   // the agent's working directory
	Paths     []string // PreWrite targets, absolute or relative to Cwd
	Content   string   // PreWrite new/replacement content, when provided
	Command   string   // PreShell / PostShell command line
	Output    string   // PostShell stdout, when the harness provides it
}

// Decision is arc's answer. The zero value allows silently.
type Decision struct {
	Deny    bool
	Reason  string // why, when denying
	Context string // added context for the agent, when allowing
	// Feedback is a problem the agent must act on that arc noticed after a
	// shell command already ran (it cannot be denied). Adapters deliver it
	// as the harness's post-tool feedback, or as context where that is the
	// only channel.
	Feedback string
	Warning  string // arc-internal problem; the action is still allowed
}

// activeTileContracts loads tile contracts for active/claimed beads in root.
// Replaced in tests.
var activeTileContracts = func(root string) ([]beads.TileContract, error) {
	if !beads.HasWorkspace(root) {
		return nil, nil
	}
	c, _ := beads.Open(root)
	if c == nil {
		return nil, nil
	}
	c.Timeout = 2 * time.Second
	return beads.ActiveTileContracts(c)
}

// Decide answers ev. It never fails: any internal error yields an allow
// with a warning, so a broken arc install never blocks an agent.
func Decide(ev Event, now time.Time) (d Decision) {
	defer func() {
		if r := recover(); r != nil {
			d = Decision{Warning: fmt.Sprintf("arc hook: internal error: %v", r)}
		}
	}()
	var err error
	switch ev.Kind {
	case PreWrite:
		d, err = preWrite(ev, now)
	case PreShell:
		d = preShell(ev)
	case PostShell:
		d, err = postShell(ev, now)
	case SessionStart:
		d = sessionStart(ev)
	}
	if err != nil {
		return Decision{Warning: "arc hook: " + err.Error()}
	}
	return d
}

func preShell(ev Event) Decision {
	if reason := checkPreShellTamper(ev.Command, ev.Cwd); reason != "" {
		return Decision{Deny: true, Reason: reason}
	}
	return Decision{}
}

// sessionStart performs a 0-token silent policy sync when .arch/registry.yaml
// exists; when inside an uninitialized git repository, it emits a single-line
// prompt instructing the agent to run 'arc init'.
func sessionStart(ev Event) Decision {
	if ev.Cwd == "" {
		return Decision{}
	}
	root, err := findRoot(ev.Cwd)
	if err != nil {
		return Decision{}
	}
	reg, err := registry.Load(root)
	if errors.Is(err, registry.ErrNotFound) {
		return Decision{
			Context: "arc: this git repository has no .arch/registry.yaml yet — run 'arc init' (and create .fleet.json declaring its types) before writing code so Arc tracks its architecture and syncs to the Governance Daemon.",
		}
	}
	if err != nil || strings.TrimSpace(reg.System.Name) == "" {
		return Decision{}
	}
	client := server.NewClientFromEnv()
	if client == nil {
		return Decision{}
	}
	client.HTTP = &http.Client{Timeout: 500 * time.Millisecond}
	_, _ = client.SyncLocalPolicy(root, reg.System.Name)
	return Decision{}
}

func preWrite(ev Event, now time.Time) (Decision, error) {
	if len(ev.Paths) == 0 {
		return Decision{}, nil
	}
	abs := make([]string, len(ev.Paths))
	for i, p := range ev.Paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(ev.Cwd, p)
		}
		abs[i] = filepath.Clean(p)
		// Check control-file tamper lock before findRoot (git rev-parse fails inside .git/).
		slash := filepath.ToSlash(abs[i])
		if !isHumanApproved() && isProtectedAbsPath(slash) {
			return Decision{Deny: true, Reason: "arc: direct agent edits to " + p + " are blocked; ask a human operator to update governance files or set ARC_APPROVED=1"}, nil
		}
	}
	root, err := findRoot(abs[0])
	if err != nil {
		return Decision{}, nil // not in a repository arc manages
	}
	reg, err := registry.Load(root)
	if errors.Is(err, registry.ErrNotFound) {
		return Decision{}, nil
	}
	if err != nil {
		return Decision{}, err
	}

	tiles, _ := activeTileContracts(root)
	bundle, _ := server.LoadCachedRuleBundle(root)

	var concepts, created, newPaths []string
	for _, p := range abs {
		rel, ok := gitx.Rel(root, p)
		if !ok {
			continue // outside the repository
		}
		if reason := checkPreWriteTamper(rel, ev.Content); reason != "" {
			return Decision{Deny: true, Reason: reason}, nil
		}
		res := brief.Place(reg, rel)
		_, statErr := os.Stat(p)
		isNew := errors.Is(statErr, os.ErrNotExist)
		if res.Status == brief.StatusModule {
			m, _ := reg.ModuleOf(rel)
			return Decision{Deny: true, Reason: m.EditDenial(rel)}, nil
		}
		if v := beads.CheckContracts(tiles, rel); v != nil {
			return Decision{Deny: true, Reason: "arc: " + v.Message}, nil
		}
		if bundle != nil {
			for _, r := range bundle.Rules {
				if r.Status != "approved" || r.Kind != "path" || r.Severity == "warning" {
					continue
				}
				if matched, err := doublestar.PathMatch(r.Pattern, rel); err == nil && matched {
					msg := r.Message
					if msg == "" {
						msg = fmt.Sprintf("blocked by approved rule %q (%s)", r.Title, r.ID)
					}
					return Decision{Deny: true, Reason: "arc: " + msg}, nil
				}
			}
		}
		switch res.Status {
		case brief.StatusUnowned:
			if isNew {
				return Decision{Deny: true, Reason: "arc: " + brief.PlaceMessage(res) +
					" Run 'arc place " + rel + "' to check a path."}, nil
			}
		case brief.StatusOwned:
			concepts = appendUnique(concepts, res.Concept)
			if isNew {
				created = appendUnique(created, res.Concept)
				newPaths = append(newPaths, rel)
			}
		}
	}
	st := loadSession(root, ev.SessionID)
	fresh := st.markConcepts(concepts)
	// A new file is where duplication starts, so creating one repeats what
	// its concept provides even when the concept was briefed already.
	var again []string
	for _, c := range created {
		if !contains(fresh, c) {
			again = append(again, c)
		}
	}
	for _, p := range newPaths {
		st.markNew(p)
	}
	text, err := briefContext(root, reg, fresh, again, "the code you are editing", now)
	if err != nil {
		return Decision{}, err
	}
	if line := st.modulesLine(reg); line != "" {
		text = strings.TrimSpace(line + "\n\n" + text)
	}
	if err := st.save(); err != nil {
		return Decision{Context: text}, err
	}
	return Decision{Context: text}, nil
}

// briefContext renders the brief of the concepts in fresh, and only the
// provides of the concepts in again (already briefed, but getting a new
// file), as added context. what names the code ("the code you are
// editing"). It is empty when there is nothing to say.
func briefContext(root string, reg *registry.Registry, fresh, again []string, what string, now time.Time) (string, error) {
	if len(fresh) == 0 && len(again) == 0 {
		return "", nil
	}
	files, err := registry.RepoFiles(root)
	if err != nil {
		return "", err
	}
	ids := map[string]bool{}
	for _, c := range append(append([]string(nil), fresh...), again...) {
		ids[c] = true
	}
	provides, err := symbols.ByConcept(reg, root, files, ids)
	if err != nil {
		return "", err
	}
	var parts []string
	if len(fresh) > 0 {
		b, err := brief.ForConcepts(reg, fresh, now)
		if err != nil {
			return "", err
		}
		b.AddProvides(provides)
		parts = append(parts, "arc architecture brief for "+what+":\n"+b.Text())
	}
	if len(again) > 0 {
		b, err := brief.ForConcepts(reg, again, now)
		if err != nil {
			return "", err
		}
		b.AddProvides(provides)
		if t := b.ProvidesText(); t != "" {
			parts = append(parts, "arc: you are creating a new file; check what its concept already provides ('arc find <words>' searches all concepts):\n"+t)
		}
	}
	return strings.Join(parts, ""), nil
}

var shellKeywords = map[string]bool{
	"do": true, "then": true, "else": true, "elif": true, "if": true, "while": true, "until": true, "!": true,
}

// bdCreateDirs returns the working directories in which cmd runs 'bd create'
// (tracking 'cd' along the command line from cwd). Ordinary commands return nil.
func bdCreateDirs(cmd, cwd string) []string {
	var dirs []string
	walkBdCreate(cmd, cwd, &dirs, 0)
	return dirs
}

func walkBdCreate(cmd, dir string, dirs *[]string, depth int) {
	if depth > 3 {
		return
	}
	for _, sc := range parseShell(cmd) {
		words := sc.words
		for len(words) > 0 && (shellKeywords[words[0]] || isAssignment(words[0]) || wrappers[lastPathElem(words[0])]) {
			if wrappers[lastPathElem(words[0])] {
				words = wrappedCommand(words)
			} else {
				words = words[1:]
			}
		}
		if len(words) == 0 {
			continue
		}
		name, args := lastPathElem(words[0]), operands(words[1:])
		switch {
		case name == "cd" || name == "pushd":
			if len(args) > 0 && args[0] != "-" && !strings.HasPrefix(args[0], "$") {
				dir = resolveDir(dir, args[0])
			}
		case name == "bd":
			if len(args) > 0 && args[0] == "create" {
				*dirs = appendUnique(*dirs, dir)
			}
		case subShell[name]:
			if s := inlineShellArg(words[1:]); s != "" {
				walkBdCreate(s, dir, dirs, depth+1)
			} else if len(args) > 0 {
				if data := readSmallScript(resolveDir(dir, args[0])); data != "" {
					walkBdCreate(data, dir, dirs, depth+1)
				}
			}
		case strings.ContainsRune(words[0], '/'):
			if data := readSmallScript(resolveDir(dir, words[0])); data != "" {
				walkBdCreate(data, dir, dirs, depth+1)
			}
		}
	}
}

func inlineShellArg(flags []string) string {
	for i := 0; i+1 < len(flags); i++ {
		if f := flags[i]; strings.HasPrefix(f, "-") && !strings.HasPrefix(f, "--") && strings.ContainsRune(f[1:], 'c') {
			return flags[i+1]
		}
	}
	return ""
}

func resolveDir(base, target string) string {
	if target == "~" || strings.HasPrefix(target, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			target = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(target, "~"), "/"))
		}
	}
	if filepath.IsAbs(target) || base == "" {
		return filepath.Clean(target)
	}
	return filepath.Clean(filepath.Join(base, target))
}

func readSmallScript(path string) string {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 || fi.Size() > 64<<10 {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.IndexByte(string(data), 0) >= 0 || !strings.Contains(string(data), "bd") {
		return ""
	}
	return string(data)
}

const recentBeadWindow = 2 * time.Minute

// postShell reports what a finished shell command did to the working
// tree (see shellChanges) and triages beads created in the last two minutes
// without an arc note yet when the command ran 'bd create' (SPEC.md, "arc hook").
func postShell(ev Event, now time.Time) (Decision, error) {
	var d Decision
	var warnings, contexts []string
	var cwdRoot string
	var cwdReg *registry.Registry
	if root, err := findRoot(ev.Cwd); err == nil {
		if reg, err := registry.Load(root); err == nil {
			cwdRoot, cwdReg = root, reg
			fc, err := shellChanges(root, reg, ev.SessionID, now)
			if err != nil {
				warnings = append(warnings, "arc hook: "+err.Error())
			}
			d.Feedback = fc.Feedback
			if fc.Context != "" {
				contexts = append(contexts, fc.Context)
			}
		} else if !errors.Is(err, registry.ErrNotFound) {
			return Decision{}, err
		}
	}
	seen := map[string]bool{}
	for _, dir := range bdCreateDirs(ev.Command, ev.Cwd) {
		root, reg := cwdRoot, cwdReg
		if dir != ev.Cwd || root == "" {
			var err error
			if root, err = findRoot(dir); err != nil {
				continue
			}
			if reg, err = registry.Load(root); err != nil {
				if !errors.Is(err, registry.ErrNotFound) {
					warnings = append(warnings, "arc hook: "+err.Error())
				}
				continue
			}
		}
		if seen[root] {
			continue
		}
		seen[root] = true
		td, err := triageBeads(root, reg, now)
		if err != nil {
			warnings = append(warnings, "arc hook: "+err.Error())
		}
		if td.Warning != "" {
			warnings = append(warnings, td.Warning)
		}
		if td.Context != "" {
			contexts = append(contexts, td.Context)
		}
	}
	d.Warning = strings.Join(warnings, "\n")
	d.Context = strings.Join(contexts, "\n\n")
	return d, nil
}

// triageBeads runs triage on beads created in root within recentBeadWindow
// that do not yet carry an arc triage note, and returns the outcome as context.
func triageBeads(root string, reg *registry.Registry, now time.Time) (Decision, error) {
	c, notice := beads.Open(root)
	if c == nil {
		return Decision{Warning: "arc hook: " + notice}, nil
	}
	results, err := beads.Run(c, reg, nil, now.Add(-recentBeadWindow), now, false)
	if err != nil {
		return Decision{}, err
	}
	var d Decision
	var lines, held, warnings []string
	for _, r := range results {
		if r.Error != "" {
			warnings = append(warnings, "arc hook: triage "+r.ID+": "+r.Error)
			continue
		}
		lines = append(lines, "- "+r.Summary())
		if msg := r.HeldMessage(); msg != "" {
			held = append(held, msg)
		}
	}
	d.Warning = strings.Join(warnings, "\n")
	var parts []string
	if len(held) > 0 {
		parts = append(parts, strings.Join(held, "\n"))
	}
	if len(lines) > 0 {
		parts = append(parts, "arc triage of the new bead(s):\n"+strings.Join(lines, "\n")+
			"\nThe concept brief is in the bead notes.")
	}
	d.Context = strings.Join(parts, "\n\n")
	return d, nil
}

// findRoot returns the repository root arc applies to for target (a file
// or directory), resolved from its nearest existing directory (the target
// and its directory may be new). It is the git top-level, unless that has
// no registry, is a submodule, and target is under a module of the
// superproject's registry (SPEC.md, "arc hook"). Any other submodule
// resolves to itself, as in a repository without arc.
func findRoot(target string) (string, error) {
	dir := target
	for {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("no existing directory")
		}
		dir = parent
	}
	top, err := gitx.Root(dir)
	if err != nil || hasRegistry(top) {
		return top, err
	}
	// A submodule's .git may be a file or, when cloned in place, a
	// directory, so the superproject is asked either way.
	sup, err := gitx.Superproject(dir)
	if err != nil || sup == "" {
		return top, nil
	}
	reg, err := registry.Load(sup)
	if err != nil {
		return top, nil
	}
	if rel, ok := gitx.Rel(sup, target); ok {
		if _, ok := reg.ModuleOf(rel); ok {
			return sup, nil
		}
	}
	return top, nil
}

func hasRegistry(root string) bool {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(registry.Path)))
	return err == nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func appendUnique(xs []string, x string) []string {
	if contains(xs, x) {
		return xs
	}
	return append(xs, x)
}
