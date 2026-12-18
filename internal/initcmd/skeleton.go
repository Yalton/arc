package initcmd

import (
	"strconv"
	"strings"
)

// skeleton returns the registry YAML for a fresh repository; beads sets
// beads: true. It is written as text, not marshalled, so the comments
// survive for human editors. It holds only the keys a new repository needs;
// SPEC.md ("Registry schema") documents the rest (arc-yhi).
func skeleton(name string, concepts []draft, dataDirs []string, beads bool) string {
	var b strings.Builder
	b.WriteString(`# arc architecture registry. Schema: SPEC.md, "Registry schema"; optional
# keys (non_goals, boundaries, flags, removals, modules, checks) go here too.
# Add a concept with 'arc concept add'; after a hand edit run 'arc validate'.
version: 1

system:
  name: ` + strconv.Quote(name) + `
  summary: |
    TODO: 3-5 lines on what the system does and for whom.

# Tests, docs, lockfiles, build manifests and tool metadata are ignored by
# default; list any other files placement checks should skip under ignore.
ignore_defaults: true
`)
	if len(dataDirs) == 0 {
		b.WriteString("ignore: []\n\n")
	} else {
		b.WriteString("# Folders holding no code (data, assets), found by 'arc init --scan'.\nignore:\n")
		for _, d := range dataDirs {
			b.WriteString("  - " + strconv.Quote(d) + "\n")
		}
		b.WriteString("\n")
	}
	if len(concepts) == 0 {
		b.WriteString("# One entry per domain concept; each file is owned by at most one.\nconcepts: []\n")
	} else {
		b.WriteString("# Drafts proposed by 'arc init --scan': refine, then drop draft: true.\nconcepts:\n")
		for _, c := range concepts {
			b.WriteString("  - id: " + strconv.Quote(c.id) + "\n")
			b.WriteString("    name: " + strconv.Quote(c.name) + "\n")
			b.WriteString("    summary: TODO\n")
			quoted := make([]string, len(c.paths))
			for i, p := range c.paths {
				quoted[i] = strconv.Quote(p)
			}
			b.WriteString("    paths: [" + strings.Join(quoted, ", ") + "]\n")
			if c.script != "" {
				// Scripts run directly have no importers; without a kind
				// AUDIT-DEAD would flag the concept (arc-jt6).
				b.WriteString("    kind: entrypoint # " + c.script + " is run directly; confirm or remove\n")
			}
			b.WriteString("    draft: true\n")
		}
	}
	b.WriteString(`
limits:
  file_lines: 1000
  function_lines: 150

# true when the repository tracks work in beads.
beads: ` + strconv.FormatBool(beads) + `
`)
	return b.String()
}
