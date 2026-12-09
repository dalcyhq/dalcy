package project

import (
	"bytes"
	"fmt"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/token"
)

// legacyVersionKey is the former name of the `version` key.
const legacyVersionKey = "dalcy"

// renamedVersionKey returns the error for a file whose top level has the key `dalcy`, the former name of `version`.
// It runs before the strict decode, which would report the key only as unknown. A loose decode finds the key as the
// strict decode would, whatever YAML form brings it in, and the syntax tree gives its place. The tree alone also
// finds it where the loose decode fails, such as under a tag on the whole file.
func renamedVersionKey(name string, data []byte, tree *ast.File) (Diagnostic, bool) {
	var tk *token.Token
	if len(tree.Docs) > 0 {
		anchors := map[string]ast.Node{}
		for _, n := range ast.Filter(ast.AnchorType, tree.Docs[0]) {
			if a, ok := n.(*ast.AnchorNode); ok && a.Name != nil {
				anchors[a.Name.GetToken().Value] = a.Value
			}
		}
		tk = findMapKey(tree.Docs[0].Body, legacyVersionKey, anchors, 0)
	}
	var top map[string]any
	decoded := false
	if err := yaml.Unmarshal(data, &top); err == nil {
		_, decoded = top[legacyVersionKey]
	}
	if tk == nil && !decoded {
		return Diagnostic{}, false
	}
	d := Diagnostic{Severity: SeverityError, Code: CodeVersion, File: name, Path: legacyVersionKey,
		Message: fmt.Sprintf("the key `dalcy` was renamed to `version`; change `dalcy: %d` to `version: %d`",
			FormatVersion, FormatVersion)}
	if tk != nil && tk.Position != nil {
		d.Line, d.Column = tk.Position.Line, keyColumn(data, tk.Position)
	}
	return d, true
}

// maxMergeDepth bounds the merges findMapKey follows, so that an alias cycle ends.
const maxMergeDepth = 16

// findMapKey returns the token of key in the mapping n, looking through anchors, tags, explicit keys, aliases and
// merges. A key written in the mapping itself comes before one merged into it, as in a decode.
func findMapKey(n ast.Node, key string, anchors map[string]ast.Node, depth int) *token.Token {
	if depth > maxMergeDepth {
		return nil
	}
	switch v := unwrapNode(n).(type) {
	case *ast.AliasNode:
		if v.Value == nil {
			return nil
		}
		return findMapKey(anchors[v.Value.GetToken().Value], key, anchors, depth+1)
	case *ast.SequenceNode:
		for _, item := range v.Values {
			if tk := findMapKey(item, key, anchors, depth+1); tk != nil {
				return tk
			}
		}
	case ast.MapNode:
		var merged []ast.Node
		for it := v.MapRange(); it.Next(); {
			switch k := unwrapNode(it.Key()).(type) {
			case *ast.MergeKeyNode:
				merged = append(merged, it.Value())
			case *ast.StringNode:
				if k.Value == key {
					return k.GetToken()
				}
			}
		}
		for _, m := range merged {
			if tk := findMapKey(m, key, anchors, depth+1); tk != nil {
				return tk
			}
		}
	}
	return nil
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

// keyColumn returns the column of the key whose token is at pos. The parser places a key that follows a tag on the
// space before it, so the column moves past spaces to the key's first character.
func keyColumn(data []byte, pos *token.Position) int {
	lines := bytes.Split(data, []byte("\n"))
	if pos.Line < 1 || pos.Line > len(lines) {
		return pos.Column
	}
	line := []rune(string(lines[pos.Line-1]))
	col := pos.Column
	for col >= 1 && col <= len(line) && line[col-1] == ' ' {
		col++
	}
	return col
}
