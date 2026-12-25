package project

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// Revision names the exact bytes of a project file.
func Revision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// PlanOps returns the project file src with ops added to the end of its `ops` list, and the index of each op in the new
// list. With replace, a layer.add with the ID of a layer in the list takes that layer's place instead, and at least one
// op must do so. With beforeCuts the ops, which must be layers, go before the first range.cut of the list instead of to
// its end. The file is kept as written, except that the `ops` list is written out again, so comments inside it are lost.
func PlanOps(src []byte, ops []Op, replace, beforeCuts bool) (candidate []byte, at []int, err error) {
	tree, err := parser.ParseBytes(src, 0)
	if err != nil {
		return nil, nil, err
	}
	var f File
	if err := yaml.Unmarshal(src, &f); err != nil {
		return nil, nil, err
	}
	list, at, err := placeOps(f.Ops, ops, replace, beforeCuts)
	if err != nil {
		return nil, nil, err
	}
	block, err := yaml.Marshal(map[string][]Op{"ops": list})
	if err != nil {
		return nil, nil, err
	}

	if len(tree.Docs) > 0 {
		if m, ok := tree.Docs[0].Body.(*ast.MappingNode); ok && m.IsFlowStyle {
			return nil, nil, errors.New("the project's top level is a flow mapping ({...}); write it as a block mapping to use edit plan")
		}
	}
	lines := strings.SplitAfter(string(src), "\n")
	first, last := len(lines), len(lines) // the lines of the old `ops` entry are [first, last)
	if len(tree.Docs) > 0 {
		for _, mv := range topEntries(tree.Docs[0].Body) {
			if mv.Key.String() == "ops" {
				first, last = mv.Key.GetToken().Position.Line-1, lastLine(mv.Value)
			}
		}
	}
	text := strings.Join(lines[:first], "")
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	rest := ""
	if last < len(lines) {
		rest = strings.Join(lines[last:], "")
	}
	return []byte(text + string(block) + rest), at, nil
}

// placeOps puts ops into list and returns the index of each.
func placeOps(list, ops []Op, replace, beforeCuts bool) ([]Op, []int, error) {
	old := len(list)
	cut := old // where new ops go
	if beforeCuts {
		if slices.ContainsFunc(ops, func(o Op) bool { return o.Op != OpLayerAdd }) {
			return nil, nil, errors.New("--before-cuts takes only layer.add ops")
		}
		if i := slices.IndexFunc(list, func(o Op) bool { return o.Op == OpRangeCut }); i >= 0 {
			cut = i
		}
	}
	var added []Op
	at := make([]int, 0, len(ops))
	for _, op := range ops {
		i := -1
		if replace && op.Op == OpLayerAdd && op.ID != "" {
			i = slices.IndexFunc(list[:old], func(o Op) bool { return o.Op == OpLayerAdd && o.ID == op.ID })
		}
		switch {
		case i < 0:
			i = old + len(added) // moved below
			added = append(added, op)
		case slices.Contains(at, i):
			return nil, nil, fmt.Errorf("--ops replaces the layer %q twice", op.ID)
		default:
			list[i] = op
		}
		at = append(at, i)
	}
	if replace && !slices.ContainsFunc(at, func(i int) bool { return i < old }) {
		return nil, nil, errors.New("--replace needs a layer.add with the id of a layer that the project has; none of the ops has one")
	}
	for n, i := range at {
		switch {
		case i >= old:
			at[n] = cut + i - old
		case i >= cut:
			at[n] = i + len(added)
		}
	}
	return slices.Insert(list, cut, added...), at, nil
}

func topEntries(body ast.Node) []*ast.MappingValueNode {
	switch n := body.(type) {
	case *ast.MappingNode:
		return n.Values
	case *ast.MappingValueNode:
		return []*ast.MappingValueNode{n}
	}
	return nil
}

// lastLine returns the last line, counting from 1, that a node reaches.
func lastLine(n ast.Node) int {
	last := 0
	ast.Walk(visitor(func(n ast.Node) {
		if tk := n.GetToken(); tk != nil {
			last = max(last, tk.Position.Line)
		}
		if s, ok := n.(*ast.SequenceNode); ok && s.End != nil {
			last = max(last, s.End.Position.Line)
		}
	}), n)
	return last
}

type visitor func(ast.Node)

func (v visitor) Visit(n ast.Node) ast.Visitor {
	v(n)
	return v
}

// PlanID names the plan that takes the project at revision base to candidate.
func PlanID(base, candidate string) string {
	return Revision([]byte(fmt.Sprintf("%s\n%s", base, candidate)))[:16]
}
