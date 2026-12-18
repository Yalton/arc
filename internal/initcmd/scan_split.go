package initcmd

import (
	"path"
	"sort"
	"strings"
)

// featureContainers name directories whose subdirectories are features
// (vertical slices): src/features/* in a React app, src/App.Api/Features/*
// in an ASP.NET project, Areas/* in MVC. --scan proposes one draft per
// feature instead of one for the whole project (arc-e1s).
var featureContainers = map[string]bool{
	"features": true, "feature": true, "domains": true, "areas": true, "slices": true,
}

// maxContainerDepth is how far below a scanned directory a feature
// container is looked for: src/App.Api/Features is depth 1 below
// src/App.Api, web/src/features depth 2 below web.
const maxContainerDepth = 3

// hintMinDirs and hintMinLines set when an unsplit draft is reported as
// looking like several concepts: that many subdirectories, each holding at
// least that many lines of code.
const (
	hintMinDirs  = 4
	hintMinLines = 300
)

// dirNode is one directory of a scanned group.
type dirNode struct {
	name, path string   // base name and repo-relative path
	files      []string // files directly inside
	all        []string // every file in the subtree
	kids       map[string]*dirNode
}

func newTree(dir string, files []string) *dirNode {
	root := &dirNode{name: path.Base(dir), path: dir, kids: map[string]*dirNode{}}
	for _, f := range files {
		rel := strings.TrimPrefix(f, dir+"/")
		n := root
		n.all = append(n.all, f)
		parts := strings.Split(rel, "/")
		for _, p := range parts[:len(parts)-1] {
			k := n.kids[p]
			if k == nil {
				k = &dirNode{name: p, path: n.path + "/" + p, kids: map[string]*dirNode{}}
				n.kids[p] = k
			}
			n = k
			n.all = append(n.all, f)
		}
		n.files = append(n.files, f)
	}
	return root
}

func (n *dirNode) sortedKids() []*dirNode {
	out := make([]*dirNode, 0, len(n.kids))
	for _, k := range n.kids {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

// isContainer reports whether n is a feature container: a conventional
// name and at least two subdirectories holding code.
func (n *dirNode) isContainer() bool {
	if !featureContainers[strings.ToLower(n.name)] {
		return false
	}
	features := 0
	for _, k := range n.kids {
		if anyCode(k.all) {
			features++
		}
	}
	return features >= 2
}

// hasContainer reports whether n, at depth below the group, is or holds a
// feature container within maxContainerDepth.
func (n *dirNode) hasContainer(depth int) bool {
	if depth > maxContainerDepth {
		return false
	}
	if n.isContainer() {
		return true
	}
	for _, k := range n.kids {
		if k.hasContainer(depth + 1) {
			return true
		}
	}
	return false
}

// splitGroup proposes the drafts for the directory g (parent is its
// conventional root, or ""). Without a feature container g is one draft
// owning g/**. With one, each feature is a draft and g's draft keeps the
// rest through globs that never reach into a feature: dir/* for loose files
// and dir/** for each sibling subtree. A glob whose files hold no code is
// proposed as an ignore entry instead.
func (res *scanResult) splitGroup(g, parent string, fs []string, env scanEnv) {
	tree := newTree(g, fs)
	if !tree.hasContainer(0) {
		d := draft{paths: []string{escPath(g) + "/**"}, base: tree.name, parent: parent, wide: wideKids(tree, env)}
		res.add(d, fs, env)
		return
	}
	var own []ownedGlob
	res.emit(tree, tree.name, 0, &own, env)
	d := draft{base: tree.name, parent: parent}
	var ownFiles []string
	for _, o := range own {
		if !anyCode(o.files) {
			res.dataDirs = append(res.dataDirs, o.glob)
			continue
		}
		d.paths = append(d.paths, o.glob)
		ownFiles = append(ownFiles, o.files...)
	}
	if len(d.paths) > 0 {
		sort.Strings(d.paths)
		res.add(d, ownFiles, env)
	}
}

// ownedGlob is one glob of a split group's own draft and the files it owns.
type ownedGlob struct {
	glob  string
	files []string
}

// emit walks n (depth below the group named group): a feature container's
// subdirectories become drafts; directories holding no container are owned
// whole by the group's draft.
func (res *scanResult) emit(n *dirNode, group string, depth int, own *[]ownedGlob, env scanEnv) {
	if !n.hasContainer(depth) {
		*own = append(*own, ownedGlob{escPath(n.path) + "/**", n.all})
		return
	}
	if len(n.files) > 0 {
		*own = append(*own, ownedGlob{escPath(n.path) + "/*", n.files})
	}
	if n.isContainer() {
		for _, k := range n.sortedKids() {
			res.add(draft{paths: []string{escPath(k.path) + "/**"}, base: k.name, parent: group}, k.all, env)
		}
		return
	}
	for _, k := range n.sortedKids() {
		res.emit(k, group, depth+1, own, env)
	}
}

// wideKids names n's subdirectories holding hintMinLines or more lines of
// code, when there are at least hintMinDirs of them: the signal that n is
// several concepts. Nil without a line counter.
func wideKids(n *dirNode, env scanEnv) []string {
	if env.lines == nil {
		return nil
	}
	var wide []string
	for _, k := range n.sortedKids() {
		total := 0
		for _, f := range k.all {
			if isCode(f) {
				total += env.lines(f)
			}
		}
		if total >= hintMinLines {
			wide = append(wide, k.name)
		}
	}
	if len(wide) < hintMinDirs {
		return nil
	}
	return wide
}

// escPath glob-escapes each component of a repo-relative directory.
func escPath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = globEscape(s)
	}
	return strings.Join(parts, "/")
}
