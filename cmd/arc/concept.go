package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/Yalton/arc/internal/registry"
)

// runConcept dispatches arc concept add (SPEC.md, "arc concept add").
func runConcept(out *output, args []string) int {
	if len(args) == 0 || args[0] != "add" {
		return out.fail(exitUsage, "concept: need a subcommand: add. Example:\n"+
			"  arc concept add store --summary \"Persists rows and blobs\" --reason \"One owner for storage\" --path \"internal/store/**\"")
	}
	fs := flag.NewFlagSet("concept add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var c registry.Concept
	var paths, rules repeatList
	fs.StringVar(&c.Name, "name", "", "display name (default: the id, capitalised)")
	fs.StringVar(&c.Summary, "summary", "", "what the concept owns (required)")
	fs.StringVar(&c.Reason, "reason", "", "why it exists and why no existing concept could own it (required)")
	fs.Var(&paths, "path", "glob of the files it owns (repeatable, required)")
	fs.StringVar(&c.Kind, "kind", "", "entrypoint, data or deploy, for code nothing imports")
	fs.Var(&rules, "rule", "short agent-facing rule (repeatable)")
	pos, err := parseInterspersed(fs, args[1:])
	if err != nil {
		return out.fail(exitUsage, "concept add: "+err.Error())
	}
	if len(pos) != 1 || pos[0] == "" {
		return out.fail(exitUsage, "concept add: need exactly one concept id")
	}
	switch {
	case c.Summary == "":
		return out.fail(exitUsage, "concept add: --summary is required")
	case c.Reason == "":
		return out.fail(exitUsage, "concept add: --reason is required")
	case len(paths) == 0:
		return out.fail(exitUsage, "concept add: at least one --path is required")
	}
	c.ID, c.Paths, c.Rules = pos[0], paths, rules
	if c.Name == "" {
		c.Name = displayName(c.ID)
	}
	return editRegistry(out, "concept add", func(data []byte) ([]byte, bool, error) {
		b, err := registry.AddConcept(data, c)
		return b, true, err
	}, func(changed []string) (string, any) {
		return fmt.Sprintf("concept add: %s owns %v", c.ID, c.Paths) + renderNote(changed), map[string]any{"concept": c}
	}, nil)
}

// displayName turns an id such as "asset-library" into "Asset library".
func displayName(id string) string {
	b := []byte(id)
	for i, ch := range b {
		if ch == '-' || ch == '_' {
			b[i] = ' '
		}
	}
	if len(b) > 0 && b[0] >= 'a' && b[0] <= 'z' {
		b[0] -= 'a' - 'A'
	}
	return string(b)
}
