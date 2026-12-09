package project

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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

// AppendOps returns the project file src with ops added to the end of its `ops` list. The file is kept as written,
// except that the `ops` list is written out again, so comments inside it are lost.
func AppendOps(src []byte, add []Op) ([]byte, error) {
	tree, err := parser.ParseBytes(src, 0)
	if err != nil {
		return nil, err
	}
	var f File
	if err := yaml.Unmarshal(src, &f); err != nil {
		return nil, err
	}
	block, err := yaml.Marshal(map[string][]Op{"ops": append(f.Ops, add...)})
	if err != nil {
		return nil, err
	}

	if len(tree.Docs) > 0 {
		if m, ok := tree.Docs[0].Body.(*ast.MappingNode); ok && m.IsFlowStyle {
			return nil, errors.New("the project's top level is a flow mapping ({...}); write it as a block mapping to use edit plan")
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
	return []byte(text + string(block) + rest), nil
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
