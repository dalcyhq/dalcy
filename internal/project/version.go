package project

import (
	"fmt"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
)

// renamedVersionKey returns the error for a file whose top level is a mapping with the key `dalcy`, the former name
// of `version`, and no `version`. It runs before the strict decode, which would report the key only as unknown. Any
// other file keeps the strict decode's diagnostics.
func renamedVersionKey(name string, data []byte, tree *ast.File) (Diagnostic, bool) {
	var top map[string]any
	if err := yaml.Unmarshal(data, &top); err != nil {
		return Diagnostic{}, false
	}
	_, legacy := top["dalcy"]
	_, current := top["version"]
	if !legacy || current {
		return Diagnostic{}, false
	}
	d := Diagnostic{Severity: SeverityError, Code: CodeVersion, File: name, Path: "dalcy",
		Message: fmt.Sprintf("the key `dalcy` was renamed to `version`; change `dalcy: %d` to `version: %d`",
			FormatVersion, FormatVersion)}
	d.Line, d.Column = topLevelKeyPosition(tree, "dalcy")
	return d, true
}

// topLevelKeyPosition returns the line and column of key where the top-level mapping writes it, or zeros when the
// key comes from elsewhere, such as a merge.
func topLevelKeyPosition(tree *ast.File, key string) (int, int) {
	if len(tree.Docs) == 0 {
		return 0, 0
	}
	m, ok := unwrapNode(tree.Docs[0].Body).(ast.MapNode)
	if !ok {
		return 0, 0
	}
	for it := m.MapRange(); it.Next(); {
		k, ok := unwrapNode(it.Key()).(*ast.StringNode)
		if !ok || k.Value != key {
			continue
		}
		if tk := k.GetToken(); tk != nil && tk.Position != nil {
			return tk.Position.Line, tk.Position.Column
		}
	}
	return 0, 0
}

// unwrapNode returns the node under any anchor, tag or explicit `? key` marker around n.
func unwrapNode(n ast.Node) ast.Node {
	for {
		switch v := n.(type) {
		case *ast.AnchorNode:
			n = v.Value
		case *ast.TagNode:
			n = v.Value
		case *ast.MappingKeyNode:
			n = v.Value
		default:
			return n
		}
	}
}
