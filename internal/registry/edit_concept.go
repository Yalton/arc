package registry

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// AddConcept returns registry YAML data with c appended to the concepts
// list (arc-xza). When the list already has block-style entries, the new
// entry is inserted as text after the last one, so every existing byte
// stays as it was; an empty or flow-style list is rewritten as a block. An
// id already in the list is an error.
func AddConcept(data []byte, c Concept) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", Path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New(Path + ": top level is not a block mapping")
	}
	root := doc.Content[0]
	var seq *yaml.Node
	next := 0 // line (1-based) of the key after concepts; 0 when last
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "concepts" {
			seq = root.Content[i+1]
			if i+2 < len(root.Content) {
				next = root.Content[i+2].Line
			}
		}
	}
	if seq != nil && seq.Kind == yaml.SequenceNode && moduleIndex(seq, c.ID) >= 0 {
		return nil, fmt.Errorf("concept %q already exists", c.ID)
	}
	node := conceptNode(c)
	if seq == nil || seq.Kind != yaml.SequenceNode || len(seq.Content) == 0 || seq.Style&yaml.FlowStyle != 0 {
		return editList(data, "concepts", true, func(s *yaml.Node) bool {
			s.Content = append(s.Content, node)
			s.Style &^= yaml.FlowStyle
			return true
		})
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{node}}); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	// Indent like the first entry: its mapping starts two columns after
	// the dash.
	pad := strings.Repeat(" ", max(seq.Content[0].Column-3, 0))
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	var entry strings.Builder
	for _, l := range strings.SplitAfter(strings.TrimRight(buf.String(), "\n"), "\n") {
		entry.WriteString(pad + strings.TrimRight(l, "\n") + eol)
	}

	lines := bytes.SplitAfter(data, []byte("\n"))
	if n := len(lines); n > 0 && len(lines[n-1]) == 0 {
		lines = lines[:n-1]
	}
	at := len(lines)
	if next > 0 {
		at = next - 1
	}
	// Blank and comment lines before the next key belong to it.
	for at > 0 && isBlankOrComment(lines[at-1]) && at-1 >= seq.Content[len(seq.Content)-1].Line {
		at--
	}
	var out bytes.Buffer
	for _, l := range lines[:at] {
		out.Write(l)
	}
	if at > 0 && !bytes.HasSuffix(lines[at-1], []byte("\n")) {
		out.WriteString(eol)
	}
	out.WriteString(entry.String())
	for _, l := range lines[at:] {
		out.Write(l)
	}
	return out.Bytes(), nil
}

// conceptNode builds the mapping for c in schema order, leaving out empty
// fields.
func conceptNode(c Concept) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	str := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	one := func(key, v string) {
		if v != "" {
			n.Content = append(n.Content, str(key), str(v))
		}
	}
	list := func(key string, vs []string) {
		if len(vs) == 0 {
			return
		}
		s := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
		for _, v := range vs {
			s.Content = append(s.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: yaml.DoubleQuotedStyle})
		}
		n.Content = append(n.Content, str(key), s)
	}
	one("id", c.ID)
	one("name", c.Name)
	one("summary", c.Summary)
	one("reason", c.Reason)
	one("kind", c.Kind)
	list("paths", c.Paths)
	list("rules", c.Rules)
	return n
}

// PromoteConcept returns registry YAML data with the draft concept id
// finished (arc-fkf): non-empty fields of c (name, summary, reason, kind,
// rules) replace the entry's, and draft: true is removed. Other entries
// keep their content and comments. An unknown id or a concept that is not a
// draft is an error.
func PromoteConcept(data []byte, id string, c Concept) ([]byte, error) {
	var ferr error
	out, err := editList(data, "concepts", false, func(seq *yaml.Node) bool {
		i := moduleIndex(seq, id)
		if i < 0 {
			ferr = fmt.Errorf("concept %q not found", id)
			return false
		}
		m := seq.Content[i]
		if v := mapValue(m, "draft"); v == nil || v.Value != "true" {
			ferr = fmt.Errorf("concept %q is not a draft", id)
			return false
		}
		set := func(key, v string) {
			if v != "" {
				setMapValue(m, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v})
			}
		}
		set("name", c.Name)
		set("summary", c.Summary)
		set("reason", c.Reason)
		set("kind", c.Kind)
		if len(c.Rules) > 0 {
			s := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			for _, r := range c.Rules {
				s.Content = append(s.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: r})
			}
			setMapValue(m, "rules", s)
		}
		deleteMapKey(m, "draft")
		return true
	})
	if ferr != nil {
		return nil, ferr
	}
	if err == nil && bytes.Equal(out, data) {
		return nil, errors.New("concepts list not found")
	}
	return out, err
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			return m.Content[j+1]
		}
	}
	return nil
}

// setMapValue replaces key's value in m, keeping its position and line
// comment, or appends the pair.
func setMapValue(m *yaml.Node, key string, v *yaml.Node) {
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			v.LineComment = ""
			m.Content[j+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

func deleteMapKey(m *yaml.Node, key string) {
	for j := 0; j+1 < len(m.Content); j += 2 {
		if m.Content[j].Value == key {
			m.Content = append(m.Content[:j], m.Content[j+2:]...)
			return
		}
	}
}
