package audit

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Yalton/arc/internal/registry"
)

const (
	likeC4Begin = "// arc:likec4:begin"
	likeC4End   = "// arc:likec4:end"
)

var nonIdent = regexp.MustCompile(`[^A-Za-z0-9_]+`)

func c4Ident(s string) string {
	id := nonIdent.ReplaceAllString(strings.TrimSpace(s), "_")
	id = strings.Trim(id, "_")
	if id == "" {
		return "component"
	}
	if id[0] >= '0' && id[0] <= '9' {
		id = "_" + id
	}
	return id
}

// boxSummaryMax is the longest text LikeC4 shows whole inside a component
// box; longer text is cut mid-word with an ellipsis.
const boxSummaryMax = 180

// boxSummary shortens a concept summary for the box on the diagram: s itself
// when it fits, else its first sentence when that fits, else s cut after the
// last clause (", " "; " ": ") or word that fits, with "…". The full text
// stays in the element's description, shown when the box is selected.
func boxSummary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= boxSummaryMax {
		return s
	}
	if i := strings.Index(s, ". "); i > 0 && i+1 <= boxSummaryMax {
		return s[:i+1]
	}
	cut := s[:boxSummaryMax-len(" …")]
	for _, sep := range []string{", ", "; ", ": "} {
		if i := strings.LastIndex(cut, sep); i > boxSummaryMax/2 {
			return cut[:i+1] + " …"
		}
	}
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return cut + " …"
}

func c4Quote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s + "'"
}

// RenderLikeC4 renders an Operation-Map-compatible LikeC4 model
// and views for reg and g with 0 LLM tokens. Every view carries an explicit
// description and autoLayout directive, and large components (>10 files) get
// dedicated nested sub-views so the index view stays readable.
func RenderLikeC4(reg *registry.Registry, g *GraphReport) string {
	sysID := c4Ident(reg.System.Name)
	pl := placeLikeC4(reg, sysID)
	ref, in := pl.ref, pl.indent
	var b strings.Builder
	b.WriteString(likeC4Begin + "\n")
	b.WriteString("// Generated deterministically by 'arc sync'. Manual notes outside these markers are preserved.\n")
	// No specification block: the kinds used here (system, component, uses)
	// come from the shared base grammar in _spec.c4 (arc-dy8).
	b.WriteString("model {\n")
	b.WriteString(pl.open)
	fmt.Fprintf(&b, "%s  %s = %s %s {\n", in, sysID, pl.kind, c4Quote(reg.System.Name))
	if sum := strings.TrimSpace(reg.System.Summary); sum != "" {
		fmt.Fprintf(&b, "%s    description %s\n", in, c4Quote(sum))
	}
	var largeComps []GraphNode
	for _, n := range g.Nodes {
		cid := c4Ident(n.ID)
		title := n.Name
		if title == "" {
			title = n.ID
		}
		fmt.Fprintf(&b, "%s    %s = component %s {\n", in, cid, c4Quote(title))
		if n.Summary != "" {
			if short := boxSummary(n.Summary); short != n.Summary {
				fmt.Fprintf(&b, "%s      summary %s\n", in, c4Quote(short))
			}
			fmt.Fprintf(&b, "%s      description %s\n", in, c4Quote(n.Summary))
		}
		fmt.Fprintf(&b, "%s      technology %s\n", in, c4Quote(fmt.Sprintf("%d files, %d symbols", n.FileCount, n.SymbolCount)))
		b.WriteString(in + "    }\n")
		if n.FileCount > 10 {
			largeComps = append(largeComps, n)
		}
	}
	b.WriteString(in + "  }\n")
	b.WriteString(pl.close + "\n")
	// Edges carry no title: LikeC4's auto-layout places edge labels where a
	// reader cannot tell which line they belong to (arc-c4w). The import
	// count is in the description, shown when the edge is selected.
	for _, e := range g.Edges {
		fmt.Fprintf(&b, "  %s.%s -[uses]-> %s.%s {\n    description %s\n  }\n",
			ref, c4Ident(e.From),
			ref, c4Ident(e.To),
			c4Quote(fmt.Sprintf("imports (%d)", e.Count)),
		)
	}
	for _, e := range g.Runtime {
		// Runtime links are few, so they carry a short title and a solid line
		// to tell them from the untitled dashed import edges.
		fmt.Fprintf(&b, "  %s.%s -[uses]-> %s.%s {\n    title %s\n    description %s\n    style {\n      line solid\n    }\n    metadata {\n      runtime 'yes'\n    }\n  }\n",
			ref, c4Ident(e.From),
			ref, c4Ident(e.To),
			c4Quote(e.Via),
			c4Quote("runtime: "+e.Via),
		)
	}
	b.WriteString("}\n\n")
	writeLikeC4Deployment(&b, reg, ref)
	b.WriteString("views {\n")
	maxDeg := 0
	degMap := map[string]int{}
	viewEdges := withRuntimeForViews(g.Edges, g.Runtime)
	for _, e := range viewEdges {
		degMap[e.From]++
		degMap[e.To]++
	}
	for _, d := range degMap {
		if d > maxDeg {
			maxDeg = d
		}
	}
	if len(g.Nodes) <= 10 && len(viewEdges) <= 16 && maxDeg <= 6 {
		b.WriteString("  view index {\n")
		fmt.Fprintf(&b, "    title %s\n", c4Quote(reg.System.Name+" — L4 Components"))
		fmt.Fprintf(&b, "    description %s\n", c4Quote("Auto-generated L4 component dependency map for "+reg.System.Name))
		fmt.Fprintf(&b, "    include %s.*\n", ref)
		b.WriteString("    autoLayout TopBottom\n")
		b.WriteString("  }\n")
		for _, lc := range largeComps {
			cid := c4Ident(lc.ID)
			fmt.Fprintf(&b, "\n  view %s_%s of %s.%s {\n", sysID, cid, ref, cid)
			fmt.Fprintf(&b, "    title %s\n", c4Quote(lc.Name+" — Component Focus"))
			fmt.Fprintf(&b, "    description %s\n", c4Quote(fmt.Sprintf("Focused view for %s (%d files, %d symbols)", lc.ID, lc.FileCount, lc.SymbolCount)))
			fmt.Fprintf(&b, "    include %s.%s\n", ref, cid)
			b.WriteString("    autoLayout LeftRight\n")
			b.WriteString("  }\n")
		}
	} else {
		// Partition >10-node or dense systems by connectivity so every canvas
		// satisfies ARCH-READABILITY and keeps linked components together.
		writePartitionedViews(&b, reg.System.Name, ref, g.Nodes, viewEdges)
	}
	writeLikeC4DeploymentView(&b, reg, sysID)
	b.WriteString("}\n")
	b.WriteString(likeC4End + "\n")
	return b.String()
}

// writePartitionedViews writes one view per connectivity part; the first is
// "index", the rest "slice_<n>".
func writePartitionedViews(b *strings.Builder, system, sysID string, nodes []GraphNode, edges []GraphEdge) {
	names := map[string]string{}
	for _, n := range nodes {
		names[n.ID] = n.Name
		if n.Name == "" {
			names[n.ID] = n.ID
		}
	}
	parts := partitionViews(nodes, edges)
	for i, p := range parts {
		vName := "index"
		if i > 0 {
			vName = fmt.Sprintf("slice_%d", i+1)
			b.WriteString("\n")
		}
		var focus, refs []string
		for _, id := range p.core {
			focus = append(focus, names[id])
		}
		for _, id := range p.all() {
			refs = append(refs, sysID+"."+c4Ident(id))
		}
		desc := fmt.Sprintf("%s and their direct dependencies", strings.Join(focus, ", "))
		switch {
		case p.links:
			desc = "Import links not drawn on the other views"
		case len(p.context) == 0 && isolatedPart(p, edges):
			desc = "Components with no import links to other components"
		}
		fmt.Fprintf(b, "  view %s {\n", vName)
		fmt.Fprintf(b, "    title %s\n", c4Quote(fmt.Sprintf("%s — L4 Components (%d/%d)", system, i+1, len(parts))))
		fmt.Fprintf(b, "    description %s\n", c4Quote(desc))
		fmt.Fprintf(b, "    include %s\n", strings.Join(refs, ", "))
		b.WriteString("    autoLayout TopBottom\n")
		b.WriteString("  }\n")
	}
}

// isolatedPart reports whether no edge touches any of p's components.
func isolatedPart(p viewPart, edges []GraphEdge) bool {
	in := map[string]bool{}
	for _, id := range p.core {
		in[id] = true
	}
	for _, e := range edges {
		if e.From != e.To && (in[e.From] || in[e.To]) {
			return false
		}
	}
	return true
}

// ErrHandWritten is returned by WriteLikeC4 when the target file exists with
// content but without arc's markers: it is a hand-written map, and arc never
// overwrites one.
var ErrHandWritten = errors.New("file has no arc markers (" + likeC4Begin + " … " + likeC4End + "), so it is a hand-written map; arc left it alone. Add the two marker lines where arc's generated block should go, or pass --out to write it elsewhere")

// WriteLikeC4 writes rendered LikeC4 content to outPath, preserving any manual
// text outside the arc:likec4:begin / arc:likec4:end markers if the file exists,
// and ensures a likec4.config.json named projectName and the base grammar
// (_spec.c4) sit alongside it, so the directory validates on its own. A file
// that exists with content but without the markers is left untouched and
// ErrHandWritten returned.
func WriteLikeC4(outPath, rendered, projectName string) error {
	dir := filepath.Dir(outPath)
	existing, err := os.ReadFile(outPath)
	if err == nil {
		s := string(existing)
		bi := strings.Index(s, likeC4Begin)
		ei := strings.Index(s, likeC4End)
		switch {
		case bi >= 0 && ei > bi:
			end := ei + len(likeC4End)
			if end < len(s) && s[end] == '\n' {
				end++
			}
			rendered = s[:bi] + rendered + s[end:]
		case strings.TrimSpace(s) != "":
			return ErrHandWritten
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, []byte(rendered), 0o644); err != nil {
		return err
	}
	if err := EnsureLikeC4Spec(dir); err != nil {
		return err
	}
	return EnsureLikeC4Config(dir, projectName)
}

// LikeC4SpecFile holds the base grammar next to arc's generated map. The
// operation map skips it and supplies its own copy of the same grammar.
const LikeC4SpecFile = "_spec.c4"

// likeC4SpecHeader marks a _spec.c4 that arc manages; arc rewrites such a
// file on every sync and leaves one without the header alone.
const likeC4SpecHeader = "// arc:likec4-spec: written by 'arc sync' (copy of the operation map base grammar). The operation map skips this file. Delete this line to maintain the file by hand.\n"

//go:embed likec4_base_spec.c4
var likeC4BaseSpec string

// EnsureLikeC4Spec writes the base grammar to dir/_spec.c4 when the file is
// missing or still managed by arc (arc-dy8). Repo maps must not define a
// specification block of their own, so arc's generated model uses only
// base-grammar kinds and a repo's hand-written files (a deployment block
// with environment and node kinds) resolve against the same grammar.
func EnsureLikeC4Spec(dir string) error {
	p := filepath.Join(dir, LikeC4SpecFile)
	if old, err := os.ReadFile(p); err == nil && !strings.HasPrefix(string(old), likeC4SpecHeader) {
		return nil
	}
	want := likeC4SpecHeader + likeC4BaseSpec
	if old, err := os.ReadFile(p); err == nil && string(old) == want {
		return nil
	}
	return os.WriteFile(p, []byte(want), 0o644)
}

// EnsureLikeC4Config writes a minimal standalone likec4.config.json in dir if
// one does not already exist, so 'npx likec4 validate' succeeds with 0 errors.
// The project is named after the registry system (projectName), never after
// the working directory, which in a linked worktree is the worktree's folder
// (arc-4d6). An empty projectName falls back to the folder above dir.
func EnsureLikeC4Config(dir, projectName string) error {
	cfgPath := filepath.Join(dir, "likec4.config.json")
	if _, err := os.Stat(cfgPath); err == nil {
		return nil
	}
	cfg := map[string]any{
		"$schema": "https://likec4.dev/schemas/config.json",
		"name":    likeC4ProjectName(dir, projectName),
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(cfgPath, append(data, '\n'), 0o644)
}

// likeC4ProjectName returns a LikeC4 project name: projectName lower-cased
// with anything but letters, digits, '-' and '_' replaced by '-'.
func likeC4ProjectName(dir, projectName string) string {
	name := strings.TrimSpace(projectName)
	if name == "" {
		name = filepath.Base(filepath.Dir(dir))
	}
	name = strings.Trim(nonProjectName.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if name == "" {
		return "architecture"
	}
	return name
}

var nonProjectName = regexp.MustCompile(`[^a-z0-9_-]+`)

// ExtractGeneratedLikeC4 returns the arc-managed block from an existing .c4
// file, or "" if no markers exist.
func ExtractGeneratedLikeC4(src string) string {
	bi := strings.Index(src, likeC4Begin)
	ei := strings.Index(src, likeC4End)
	if bi < 0 || ei <= bi {
		return ""
	}
	end := ei + len(likeC4End)
	if end < len(src) && src[end] == '\n' {
		end++
	}
	return src[bi:end]
}
