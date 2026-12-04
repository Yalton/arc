package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/brief"
	"github.com/Yalton/arc/internal/gitx"
	"github.com/Yalton/arc/internal/registry"
)

// sessionState is the per-session hook state in
// hook-<session>.json in arc's cache directory (gitx.CacheDir). Older arc versions wrote a bare JSON
// array of concept ids; it is read as Concepts.
type sessionState struct {
	// Concepts briefed this session.
	Concepts []string `json:"concepts"`
	// New lists the new files already announced this session (a brief's
	// provides repeated, or an unowned report), so a shell command run
	// later does not announce them again.
	New []string `json:"new,omitempty"`
	// Snapshot maps each dirty path, as of the last shell command, to its
	// signature (see shellChanges). nil until the first shell command of
	// the session.
	Snapshot map[string]string `json:"snapshot"`
	// Modules is the registry's modules as of the last shell command,
	// stored with Snapshot: the next command's module feedback is judged
	// by them, so a module registered by that command gets none.
	Modules []registry.Module `json:"modules,omitempty"`
	// Submodules maps a module submodule path to the 'git status
	// --porcelain' output last reported for it.
	Submodules map[string]string `json:"submodules,omitempty"`
	// ModulesShown is set once the "Installed modules" line was given.
	ModulesShown bool `json:"modules_shown,omitempty"`

	path  string // "" without a session id: nothing persists
	root  string
	dirty bool
}

var unsafeID = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// loadSession reads the state for session. Missing or corrupt state starts
// over; without a session id the state is empty and never saved.
func loadSession(root, session string) *sessionState {
	st := &sessionState{}
	if session == "" {
		return st
	}
	st.root = root
	st.path = filepath.Join(gitx.CacheDir(root), "hook-"+unsafeID.ReplaceAllString(session, "_")+".json")
	data, err := os.ReadFile(st.path)
	if err != nil {
		return st
	}
	if json.Unmarshal(data, st) != nil {
		var legacy []string
		if json.Unmarshal(data, &legacy) == nil {
			st.Concepts = legacy
		}
	}
	return st
}

// markConcepts records concepts as briefed and returns the ones not
// briefed before. Without a session id every concept is fresh.
func (st *sessionState) markConcepts(concepts []string) []string {
	if st.path == "" {
		return concepts
	}
	var fresh []string
	for _, c := range concepts {
		if !contains(st.Concepts, c) {
			fresh = append(fresh, c)
			st.Concepts = append(st.Concepts, c)
			st.dirty = true
		}
	}
	return fresh
}

// markNew records new file p as announced and reports whether it was not
// announced before.
func (st *sessionState) markNew(p string) bool {
	if contains(st.New, p) {
		return false
	}
	st.New = append(st.New, p)
	st.dirty = true
	return true
}

// modulesLine returns the once-per-session "Installed modules" line, or ""
// when the registry has no modules or it was given already. Without a
// session id it comes every time.
func (st *sessionState) modulesLine(reg *registry.Registry) string {
	if len(reg.Modules) == 0 || st.ModulesShown {
		return ""
	}
	if st.path != "" {
		st.ModulesShown, st.dirty = true, true
	}
	ids := make([]string, len(reg.Modules))
	for i, m := range reg.Modules {
		ids[i] = m.ID
	}
	return "Installed modules (use, never edit): " + strings.Join(ids, ", ") + " \u2014 arc brief for details"
}

// snapshotRegistry is the registry whose modules judge a shell command:
// the one stored with the session's snapshot, else the one in HEAD, else
// an empty one.
func (st *sessionState) snapshotRegistry(root string) *registry.Registry {
	if st.Snapshot != nil {
		return &registry.Registry{Modules: st.Modules}
	}
	if data, ok, err := gitx.FileAt(root, "HEAD", registry.Path); err == nil && ok {
		if r, err := registry.Parse(data); err == nil {
			return r
		}
	}
	return &registry.Registry{}
}

func (st *sessionState) save() error {
	if st.path == "" || !st.dirty {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, st.path); err != nil {
		return err
	}
	// Files older arc versions left in the working tree go (arc-bt4).
	gitx.RemoveLegacyCache(st.root)
	return nil
}

// Seams for tests that count the git commands module submodules cost.
var (
	gitlinks          = gitx.Gitlinks
	submoduleModified = gitx.SubmoduleModified
)

// moduleSubmodules checks each checked-out gitlink under a module of reg
// (the snapshot registry) for modified tracked files, as the gate does: the
// shell status leaves submodules out. It returns the status output per
// submodule, to store with the snapshot, and feedback for each whose
// output differs from what the session last recorded. A registry without
// modules runs no git command.
func moduleSubmodules(root string, reg *registry.Registry, st *sessionState) (map[string]string, []string) {
	subs := map[string]string{}
	if len(reg.Modules) == 0 {
		return subs, nil
	}
	links, err := gitlinks(root, modulePrefixes(reg)...)
	if err != nil {
		return subs, nil
	}
	var feedback []string
	for _, l := range links {
		m, ok := reg.ModuleOf(l)
		if !ok {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(l))
		if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
			continue // not checked out
		}
		out, err := submoduleModified(abs)
		if err != nil || out == "" {
			continue
		}
		subs[l] = out
		if st.Submodules[l] != out {
			surface := ""
			if s := m.Surface(); s != "" {
				surface = " and use its public surface: " + s
			}
			feedback = append(feedback, "module "+m.ID+": "+registry.SubmoduleDirty+"; revert them in "+l+surface+".")
		}
	}
	return subs, feedback
}

// modulePrefixes returns the literal leading directories of the module
// path globs, to scope the index listing to them. If any glob starts with
// a wildcard it returns nil: the whole index is listed.
func modulePrefixes(reg *registry.Registry) []string {
	var dirs []string
	for _, m := range reg.Modules {
		for _, p := range m.Paths {
			var lit []string
			for _, seg := range strings.Split(p, "/") {
				if strings.ContainsAny(seg, `*?[]{}\`) {
					break
				}
				lit = append(lit, seg)
			}
			if len(lit) == 0 || lit[0] == "" {
				return nil
			}
			dirs = append(dirs, strings.Join(lit, "/"))
		}
	}
	return dirs
}

// firstShellWindow bounds what the first shell command of a session is
// held responsible for: with no snapshot to compare against, a dirty file
// counts as changed by it only when modified this recently. Older dirty
// files predate the session (or at least this hook) and are not reported.
const firstShellWindow = 10 * time.Minute

// maxUnownedListed caps the unowned files one report lists.
const maxUnownedListed = 10

// shellChanges looks at the working tree after a shell command: one
// 'git status' call, compared with the session's last snapshot. A path
// counts as changed when it is dirty and its signature (porcelain code,
// modification time, size) differs from the snapshot, or, on the first
// shell command of the session, when it was modified within
// firstShellWindow. Deleted paths and non-regular files are skipped.
//
// Of the changed paths, new ones (untracked or added to the index) that no
// concept owns are returned as Feedback with the place message, once per
// path per session. Owned ones feed the brief: concepts not briefed this
// session get their brief, and a new file in an already briefed concept
// gets that concept's provides, as in a pre-write hook. Both are returned
// as Context.
func shellChanges(root string, reg *registry.Registry, session string, now time.Time) (Decision, error) {
	entries, err := gitx.WorktreeStatus(root)
	if err != nil {
		return Decision{}, err
	}
	st := loadSession(root, session)
	first := st.Snapshot == nil
	cutoff := time.Now().Add(-firstShellWindow) // file times are wall clock; now dates the brief
	before := st.snapshotRegistry(root)
	snap := make(map[string]string, len(entries))
	subs, moduleFeedback := moduleSubmodules(root, before, st)
	var concepts, created, unowned []string
	for _, e := range entries {
		isNew := e.Code == "??" || e.Code[0] == 'A'
		// 'git rm --cached' lists a path twice (staged deletion and
		// untracked); the later entry gets its own snapshot key.
		key := e.Path
		if _, dup := snap[key]; dup {
			key += "\x00" + e.Code
		}
		abs := filepath.Join(root, filepath.FromSlash(e.Path))
		fi, err := os.Lstat(abs)
		if err != nil {
			// A deleted vendored file is an edit; it has no time to
			// date, so the first command of a session never blames it.
			if m, ok := before.ModuleOf(e.Path); ok && !isNew && strings.ContainsRune(e.Code, 'D') {
				sig := e.Code + " deleted"
				snap[key] = sig
				if !first && st.Snapshot[key] != sig {
					moduleFeedback = append(moduleFeedback, m.EditDenial(e.Path)+" Revert the change.")
				}
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		sig := fmt.Sprintf("%s %d %d", e.Code, fi.ModTime().UnixNano(), fi.Size())
		snap[key] = sig
		if first && fi.ModTime().Before(cutoff) || !first && st.Snapshot[key] == sig {
			continue
		}
		if m, ok := before.ModuleOf(e.Path); ok {
			// New files there are generated ones (Godot's *.uid and
			// *.import), as in the gate; pre-write denies agent ones.
			if !isNew {
				moduleFeedback = append(moduleFeedback, m.EditDenial(e.Path)+" Revert the change.")
			}
			continue
		}
		res := brief.Place(reg, e.Path)
		switch res.Status {
		case brief.StatusUnowned:
			if isNew && st.markNew(e.Path) {
				unowned = append(unowned, brief.PlaceMessage(res))
			}
		case brief.StatusOwned:
			concepts = appendUnique(concepts, res.Concept)
			if isNew && st.markNew(e.Path) {
				created = appendUnique(created, res.Concept)
			}
		}
	}
	if st.path != "" {
		st.Snapshot, st.Modules, st.Submodules, st.dirty = snap, reg.Modules, subs, true
	}
	fresh := st.markConcepts(concepts)
	var again []string
	for _, c := range created {
		if !contains(fresh, c) {
			again = append(again, c)
		}
	}
	var d Decision
	if d.Context, err = briefContext(root, reg, fresh, again, "the code your last command changed", now); err != nil {
		return Decision{}, err
	}
	var parts []string
	if len(moduleFeedback) > 0 {
		parts = append(parts, strings.Join(moduleFeedback, "\n"))
	}
	if len(unowned) > 0 {
		lines := unowned
		if len(lines) > maxUnownedListed {
			lines = append(lines[:maxUnownedListed:maxUnownedListed],
				fmt.Sprintf("... and %d more ('arc gate' lists them all)", len(unowned)-maxUnownedListed))
		}
		parts = append(parts, "arc: your last command created file(s) that no registry concept owns, so 'arc gate' will fail on them. "+
			"Move each into an existing concept's paths, or register an owner in "+registry.Path+" with a reason:\n- "+
			strings.Join(lines, "\n- "))
	}
	d.Feedback = strings.Join(parts, "\n\n")
	return d, st.save()
}
