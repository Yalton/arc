package audit

import (
	"fmt"
	"strings"

	"github.com/Yalton/arc/internal/registry"
)

// likeC4Placement says where the system element sits in the model: at the
// top level as a system, or as a container inside `extend <node>` when the
// registry sets system.likec4.extends (arc-3ky).
type likeC4Placement struct {
	ref         string // fully qualified id of the system element
	kind        string // "system" or "container"
	open, close string // the extend block around it, or empty
	indent      string // extra indent inside the extend block
}

func placeLikeC4(reg *registry.Registry, sysID string) likeC4Placement {
	l := reg.System.LikeC4
	if l == nil || l.Extends == "" {
		return likeC4Placement{ref: sysID, kind: "system"}
	}
	return likeC4Placement{
		ref:    l.Extends + "." + sysID,
		kind:   "container",
		open:   fmt.Sprintf("  extend %s {\n", l.Extends),
		close:  "  }\n",
		indent: "  ",
	}
}

// writeLikeC4Deployment writes the deployment block from
// system.likec4.deployment: one environment per entry, each node holding an
// instance of the system element ref. Nothing is written when none is set.
func writeLikeC4Deployment(b *strings.Builder, reg *registry.Registry, ref string) {
	l := reg.System.LikeC4
	if l == nil || len(l.Deployment) == 0 {
		return
	}
	b.WriteString("deployment {\n")
	for _, e := range l.Deployment {
		fmt.Fprintf(b, "  environment %s %s {\n", e.ID, c4Quote(orID(e.Title, e.ID)))
		if d := strings.TrimSpace(e.Description); d != "" {
			fmt.Fprintf(b, "    description %s\n", c4Quote(d))
		}
		for _, n := range e.Nodes {
			fmt.Fprintf(b, "    node %s %s {\n", n.ID, c4Quote(orID(n.Title, n.ID)))
			if d := strings.TrimSpace(n.Description); d != "" {
				fmt.Fprintf(b, "      description %s\n", c4Quote(d))
			}
			fmt.Fprintf(b, "      instanceOf %s\n", ref)
			b.WriteString("    }\n")
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n\n")
}

// writeLikeC4DeploymentView writes a deployment view of every environment,
// so the deployment block is drawn somewhere.
func writeLikeC4DeploymentView(b *strings.Builder, reg *registry.Registry, sysID string) {
	l := reg.System.LikeC4
	if l == nil || len(l.Deployment) == 0 {
		return
	}
	// Each level is named: `env.**` draws only the environment box, with
	// its nodes and instances collapsed into it.
	var inc []string
	for _, e := range l.Deployment {
		inc = append(inc, e.ID)
		for _, n := range e.Nodes {
			inc = append(inc, e.ID+"."+n.ID, e.ID+"."+n.ID+".*")
		}
	}
	fmt.Fprintf(b, "\n  deployment view %s_deployment {\n", sysID)
	fmt.Fprintf(b, "    title %s\n", c4Quote(reg.System.Name+" — Deployment"))
	fmt.Fprintf(b, "    description %s\n", c4Quote("Where "+reg.System.Name+" runs, from system.likec4.deployment in .arch/registry.yaml"))
	fmt.Fprintf(b, "    include %s\n", strings.Join(inc, ", "))
	b.WriteString("    autoLayout TopBottom\n")
	b.WriteString("  }\n")
}

func orID(title, id string) string {
	if strings.TrimSpace(title) != "" {
		return title
	}
	return id
}
