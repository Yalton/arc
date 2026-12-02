package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Yalton/arc/internal/audit"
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
	token := fs.String("token", server.EnvOrFileSetting("ARC_AGENT_TOKEN"), "bearer token for arc serve")
	push := fs.Bool("push", true, "push snapshot to --server / ARC_SERVER_URL when configured")
	if err := fs.Parse(args); err != nil {
		return exitUsage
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

	target := *outPath
	if target == "" {
		name := strings.TrimSpace(reg.System.Name)
		if name == "" {
			name = filepath.Base(root)
		}
		target = filepath.Join("architecture", name+".c4")
	}
	if *writeFile {
		absTarget := target
		if !filepath.IsAbs(absTarget) {
			absTarget = filepath.Join(root, filepath.FromSlash(target))
		}
		if err := audit.WriteLikeC4(absTarget, c4); err != nil {
			return out.fail(exitUsage, "sync: write LikeC4: "+err.Error())
		}
		if *stage {
			cmd := exec.Command("git", "-C", root, "add", filepath.ToSlash(target))
			_ = cmd.Run()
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
	if *writeFile {
		fmt.Fprintf(&text, "wrote %s\n", filepath.ToSlash(target))
	}
	if pushed {
		fmt.Fprintf(&text, "pushed snapshot to %s (rule cache synced: %v)\n", *serverURL, bundleSynced)
	}
	for _, f := range graph.Findings {
		fmt.Fprintf(&text, "  [%s] %s: %s\n", f.Code, f.Severity, f.Message)
	}

	out.result(strings.TrimRight(text.String(), "\n"), map[string]any{
		"system":        reg.System.Name,
		"project_type":  projectType,
		"likec4_path":   filepath.ToSlash(target),
		"written":       *writeFile,
		"pushed":        pushed,
		"bundle_synced": bundleSynced,
		"graph":         graph,
	})
	return exitOK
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
