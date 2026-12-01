package audit

import (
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

func c4Quote(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return "'" + s + "'"
}

// RenderLikeC4 renders the factual L4 LikeC4 model and views for reg and g
// with 0 LLM tokens.
func RenderLikeC4(reg *registry.Registry, g *GraphReport) string {
	sysID := c4Ident(reg.System.Name)
	var b strings.Builder
	b.WriteString(likeC4Begin + "\n")
	b.WriteString("// Generated deterministically by 'arc sync'. Manual notes outside these markers are preserved.\n")
	b.WriteString("specification {\n")
	b.WriteString("  element system\n")
	b.WriteString("  element component\n")
	b.WriteString("}\n\n")
	b.WriteString("model {\n")
	fmt.Fprintf(&b, "  %s = system %s {\n", sysID, c4Quote(reg.System.Name))
	if sum := strings.TrimSpace(reg.System.Summary); sum != "" {
		fmt.Fprintf(&b, "    description %s\n", c4Quote(sum))
	}
	for _, n := range g.Nodes {
		cid := c4Ident(n.ID)
		title := n.Name
		if title == "" {
			title = n.ID
		}
		fmt.Fprintf(&b, "    %s = component %s {\n", cid, c4Quote(title))
		if n.Summary != "" {
			fmt.Fprintf(&b, "      description %s\n", c4Quote(n.Summary))
		}
		fmt.Fprintf(&b, "      technology %s\n", c4Quote(fmt.Sprintf("%d files, %d symbols", n.FileCount, n.SymbolCount)))
		b.WriteString("    }\n")
	}
	b.WriteString("  }\n\n")
	for _, e := range g.Edges {
		fmt.Fprintf(&b, "  %s.%s -> %s.%s %s\n",
			sysID, c4Ident(e.From),
			sysID, c4Ident(e.To),
			c4Quote(fmt.Sprintf("imports (%d)", e.Count)),
		)
	}
	b.WriteString("}\n\n")
	b.WriteString("views {\n")
	b.WriteString("  view index {\n")
	fmt.Fprintf(&b, "    title %s\n", c4Quote(reg.System.Name+" — L4 Components"))
	fmt.Fprintf(&b, "    include %s.*\n", sysID)
	b.WriteString("  }\n")
	b.WriteString("}\n")
	b.WriteString(likeC4End + "\n")
	return b.String()
}

// WriteLikeC4 writes rendered LikeC4 content to outPath, preserving any manual
// text outside the arc:likec4:begin / arc:likec4:end markers if the file exists.
func WriteLikeC4(outPath, rendered string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	existing, err := os.ReadFile(outPath)
	if err == nil {
		s := string(existing)
		bi := strings.Index(s, likeC4Begin)
		ei := strings.Index(s, likeC4End)
		if bi >= 0 && ei > bi {
			end := ei + len(likeC4End)
			if end < len(s) && s[end] == '\n' {
				end++
			}
			rendered = s[:bi] + rendered + s[end:]
		}
	}
	return os.WriteFile(outPath, []byte(rendered), 0o644)
}
