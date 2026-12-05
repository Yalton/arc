package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/audit"
	"github.com/Yalton/arc/internal/registry"
	"github.com/Yalton/arc/internal/rules"
	"github.com/Yalton/arc/internal/server"
)

func runSync(out *output, args []string) int {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(out.stderr)
	writeFile := fs.Bool("write", true, "write LikeC4 model to architecture/<name>.c4")
	stage := fs.Bool("stage", false, "git add architecture/<name>.c4 after writing (for pre-commit hooks)")
	quiet := fs.Bool("quiet", false, "suppress text output on success")
	outPath := fs.String("out", "", "override LikeC4 output path (default: architecture/<system>.c4)")
	serverURL := fs.String("server", server.EnvOrFileSetting("ARC_SERVER_URL"), "arc serve URL to push snapshot and pull rule bundle")
	// Secrets never become flag defaults: flag prints defaults in --help, which
	// would leak the live token into transcripts and logs (arc-bfn).
	token := fs.String("token", "", "bearer token for arc serve (default from ARC_AGENT_TOKEN, ARC_SERVER_TOKEN or ~/.config/arc/tokens.env)")
	push := fs.Bool("push", true, "push snapshot to --server / ARC_SERVER_URL when configured")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *token == "" {
		*token = server.EnvOrFileSetting("ARC_AGENT_TOKEN")
	}
	if *token == "" {
		*token = server.EnvOrFileSetting("ARC_SERVER_TOKEN")
	}

	r, err := openRepo()
	if err != nil {
		return out.fail(exitUsage, err.Error())
	}
	root, reg, files := r.root, r.reg, r.files

	graph, err := audit.BuildGraph(root, reg, files)
	if err != nil {
		return out.fail(exitUsage, "sync: "+err.Error())
	}
	c4 := audit.RenderLikeC4(reg, graph)
	var rendered []string
	var handWritten bool

	target, resolution := *outPath, audit.LikeC4Resolution{Kind: "explicit", Path: filepath.ToSlash(*outPath)}
	if target == "" {
		resolution = audit.ResolveLikeC4(root, reg)
		target = resolution.Path
	}
	skipped, notice := resolution.Skip(), resolution.Notice()
	if notice != "" {
		fmt.Fprintf(out.stderr, "sync: %s\n", notice)
	}
	if *writeFile {
		var err error
		if handWritten, err = writeSyncMap(out, root, target, c4, reg.System.Name, skipped, *stage); err != nil {
			return out.fail(exitUsage, "sync: write LikeC4: "+err.Error())
		}
		// Refresh ARCHITECTURE.md and the agent snippets too, so a registry
		// edit followed by 'arc sync' leaves 'arc gate' passing (arc-b9a).
		if rendered, err = renderAfterSync(root, reg, *stage); err != nil {
			return out.fail(exitUsage, "sync: render: "+err.Error())
		}
	}

	projectType := readFleetProjectType(root)
	stackProf := rules.DetectStack(root)
	pushed := false
	bundleSynced := false
	if *push && strings.TrimSpace(*serverURL) != "" {
		graphJSON, _ := json.Marshal(graph)
		regJSON, _ := json.Marshal(reg)
		findings := make([]server.RepoFinding, len(graph.Findings))
		for i, f := range graph.Findings {
			findings[i] = server.RepoFinding{
				Repo:     reg.System.Name,
				Code:     f.Code,
				Severity: f.Severity,
				Path:     f.Path,
				Message:  f.Message,
			}
		}
		client := server.NewClient(*serverURL, *token)
		if *stage {
			client.HTTP.Timeout = 1500 * time.Millisecond
		}
		if err := client.PushSnapshot(server.SnapshotRequest{
			Name:         reg.System.Name,
			ProjectType:  projectType,
			Summary:      strings.TrimSpace(reg.System.Summary),
			HealthScore:  graph.HealthScore,
			StackTags:    stackProf.Tags,
			UnmappedDeps: stackProf.UnmappedDeps,
			LikeC4Source: c4,
			GraphJSON:    string(graphJSON),
			RegistryJSON: string(regJSON),
			Findings:     findings,
		}); err != nil {
			if !*stage {
				return out.fail(exitUsage, "sync: push snapshot: "+err.Error())
			}
		} else {
			pushed = true
			if _, err := client.SyncLocalCache(root, projectType); err == nil {
				bundleSynced = true
			}
			_, _ = client.SyncLocalPolicy(root, reg.System.Name)
		}
	}

	if *quiet && !out.json {
		return exitOK
	}

	var text strings.Builder
	fmt.Fprintf(&text, "sync %s: %d concepts, %d edges, %d audit findings, health %d/100\n",
		reg.System.Name, len(graph.Nodes), len(graph.Edges), len(graph.Findings), graph.HealthScore)
	if *writeFile && !handWritten && !skipped {
		fmt.Fprintf(&text, "wrote %s\n", filepath.ToSlash(target))
	}
	if len(rendered) > 0 {
		fmt.Fprintf(&text, "rendered %s\n", strings.Join(rendered, ", "))
	}
	if pushed {
		fmt.Fprintf(&text, "pushed snapshot to %s (rule cache synced: %v)\n", *serverURL, bundleSynced)
	}
	for _, f := range graph.Findings {
		fmt.Fprintf(&text, "  [%s] %s: %s\n", f.Code, f.Severity, f.Message)
	}

	out.result(strings.TrimRight(text.String(), "\n"), map[string]any{
		"system":            reg.System.Name,
		"project_type":      projectType,
		"likec4_path":       filepath.ToSlash(target),
		"written":           *writeFile && !handWritten && !skipped,
		"hand_written":      handWritten,
		"likec4_match":      resolution.Kind,
		"likec4_notice":     notice,
		"likec4_skipped":    skipped,
		"likec4_candidates": nonNil(resolution.Candidates),
		"rendered":          nonNil(rendered),
		"pushed":            pushed,
		"bundle_synced":     bundleSynced,
		"graph":             graph,
	})
	return exitOK
}

// writeSyncMap writes the generated map to target (relative to root unless
// absolute) and stages it when asked. A hand-written map is left alone with a
// notice, reported as handWritten, and never fails the pre-commit hook
// (arc-t6d); with skipped nothing is written at all.
func writeSyncMap(out *output, root, target, c4, system string, skipped, stage bool) (handWritten bool, err error) {
	if skipped {
		return false, nil
	}
	abs := target
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, filepath.FromSlash(target))
	}
	switch err = audit.WriteLikeC4(abs, c4, system); {
	case errors.Is(err, audit.ErrHandWritten):
		fmt.Fprintf(out.stderr, "sync: %s: %v\n", filepath.ToSlash(target), err)
		return true, nil
	case err != nil:
		return false, err
	}
	if stage {
		_ = exec.Command("git", "-C", root, "add", filepath.ToSlash(target)).Run()
	}
	return false, nil
}

// renderAfterSync rewrites the arc-rendered blocks (ARCHITECTURE.md,
// AGENTS.md/CLAUDE.md) from the registry. With stage (the pre-commit hook)
// it renders only when the registry has no unstaged edits, since otherwise
// the staged render would not match the staged registry, and it stages only
// rendered files that had no unstaged edits of their own, so a user's
// unrelated work in CLAUDE.md never rides into the commit.
func renderAfterSync(root string, reg *registry.Registry, stage bool) ([]string, error) {
	var dirty map[string]bool
	if stage {
		if err := exec.Command("git", "-C", root, "diff", "--quiet", "--", registry.Path).Run(); err != nil {
			return nil, nil
		}
		dirty = unstagedFiles(root, append([]string{registry.ArchitectureFile}, registry.SnippetFiles...))
	}
	changed, err := reg.Render(root)
	if err != nil || !stage || len(changed) == 0 {
		return changed, err
	}
	var add []string
	for _, f := range changed {
		if !dirty[f] {
			add = append(add, f)
		}
	}
	if len(add) > 0 {
		_ = exec.Command("git", append([]string{"-C", root, "add", "--"}, add...)...).Run()
	}
	return changed, nil
}

// unstagedFiles returns which of files have unstaged changes or are untracked.
func unstagedFiles(root string, files []string) map[string]bool {
	out := map[string]bool{}
	for _, args := range [][]string{
		{"diff", "--name-only", "--"},
		{"ls-files", "--others", "--exclude-standard", "--"},
	} {
		b, _ := exec.Command("git", append(append([]string{"-C", root}, args...), files...)...).Output()
		for _, f := range strings.Fields(string(b)) {
			out[f] = true
		}
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// readFleetProjectType reads the canonical project type from .fleet.json if present.
func readFleetProjectType(root string) string {
	data, err := os.ReadFile(filepath.Join(root, ".fleet.json"))
	if err != nil {
		return ""
	}
	var fleet struct {
		Type  string   `json:"type"`
		Types []string `json:"types"`
	}
	if json.Unmarshal(data, &fleet) != nil {
		return ""
	}
	if len(fleet.Types) > 0 {
		return fleet.Types[0]
	}
	return fleet.Type
}
