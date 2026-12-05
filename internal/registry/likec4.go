package registry

import (
	"fmt"
	"regexp"
)

// LikeC4 is system.likec4: how the map written by arc sync joins the
// operation map (arc-3ky).
type LikeC4 struct {
	// Extends is the operation-map element the repository's map extends,
	// as a dotted LikeC4 id (for example "ancillabox.inferenceRouter").
	// When set, the system is emitted as a container inside
	// `extend <Extends> { ... }`.
	Extends string `yaml:"extends,omitempty"`
	// Deployment lists the environments the system runs in. Each node
	// holds an instance of the system.
	Deployment []DeploymentEnv `yaml:"deployment,omitempty"`
}

// DeploymentEnv is one LikeC4 deployment environment.
type DeploymentEnv struct {
	ID          string           `yaml:"id"`
	Title       string           `yaml:"title,omitempty"`
	Description string           `yaml:"description,omitempty"`
	Nodes       []DeploymentNode `yaml:"nodes"`
}

// DeploymentNode is one LikeC4 deployment node inside an environment. It
// names a role (player machine, CI runner), never a VM host name: placement
// on hosts belongs to the operation map.
type DeploymentNode struct {
	ID          string `yaml:"id"`
	Title       string `yaml:"title,omitempty"`
	Description string `yaml:"description,omitempty"`
}

var (
	c4ID       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	c4DottedID = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)*$`)
)

func (v *validator) likeC4() {
	l := v.r.System.LikeC4
	if l == nil {
		return
	}
	if l.Extends != "" && !c4DottedID.MatchString(l.Extends) {
		v.add("system.likec4.extends", "%q is not a dotted LikeC4 id such as host.system", l.Extends)
	}
	envs := map[string]bool{}
	for i, e := range l.Deployment {
		entry := fmt.Sprintf("system.likec4.deployment[%d]", i)
		if !c4ID.MatchString(e.ID) {
			v.add(entry+".id", "%q is not a LikeC4 id (letters, digits, _)", e.ID)
		} else if envs[e.ID] {
			v.add(entry+".id", "duplicate environment %q", e.ID)
		}
		envs[e.ID] = true
		if len(e.Nodes) == 0 {
			v.add(entry+".nodes", "an environment needs at least one node")
		}
		nodes := map[string]bool{}
		for j, n := range e.Nodes {
			ne := fmt.Sprintf("%s.nodes[%d].id", entry, j)
			if !c4ID.MatchString(n.ID) {
				v.add(ne, "%q is not a LikeC4 id (letters, digits, _)", n.ID)
			} else if nodes[n.ID] {
				v.add(ne, "duplicate node %q", n.ID)
			}
			nodes[n.ID] = true
		}
	}
}
