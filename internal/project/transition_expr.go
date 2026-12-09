package project

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A custom transition is a formula FFmpeg's xfade evaluates for every pixel of every plane. The formula is parsed
// here, before FFmpeg runs, against a small grammar that cannot divide by zero or produce a value that is not a number,
// so the load check and the compiler read one parse, and the compiler writes the canonical text this file prints.

// Limits of a formula. A formula over a limit is refused. Together with MaxExprNumber they keep every value the formula
// can reach finite.
const (
	MaxExprLength = 256
	MaxExprDepth  = 8
	MaxExprNodes  = 64
	// MaxExprNumber is the largest literal.
	MaxExprNumber = 1e6
)

// ExprVars lists the variables of a formula. X and Y are the column and row of the pixel in the plane, W and H the
// size of the plane, P the progress of the transition, which is 1 on its first frame and falls to 0, PLANE the plane number, and A and B the pixel of the
// outgoing and incoming picture in that plane.
var ExprVars = []string{"X", "Y", "W", "H", "P", "PLANE", "A", "B"}

// ExprFunc is a function a formula may call, with the number of arguments it takes.
type ExprFunc struct {
	Name string
	Args int
}

// ExprFuncs lists the functions of a formula. Each gives a finite number for every finite argument, at any order of its
// arguments, which a test checks in FFmpeg for the edge values. `clip` is not listed: FFmpeg gives NaN when its lower
// bound is above its upper one, and the bounds are formulas. `min` and `max` do the same clamp.
var ExprFuncs = []ExprFunc{
	{"if", 3}, {"gt", 2}, {"gte", 2}, {"lt", 2}, {"lte", 2}, {"eq", 2}, {"between", 3}, {"min", 2}, {"max", 2},
	{"abs", 1}, {"floor", 1}, {"ceil", 1}, {"round", 1}, {"trunc", 1}, {"lerp", 3}, {"sin", 1},
	{"cos", 1}, {"hypot", 2},
}

// ExprValueMax is the top of the range a formula's result is clamped to: the pixels the picture is converted to
// before the transition are 8 bit.
const ExprValueMax = 255

// exprNode is one node of a parsed formula; text is its canonical form.
type exprNode struct {
	text   string
	height int
	// divisorOK is set for a node that may stand right of `/`: W, H or a literal of at least 1.
	divisorOK bool
}

type exprParser struct {
	src   string
	pos   int
	nodes int
}

// ParseTransitionExpr checks the formula and returns its canonical form, with every operation in brackets and no
// spaces. The error names the reason the formula is refused.
func ParseTransitionExpr(src string) (string, error) {
	if len(src) > MaxExprLength {
		return "", fmt.Errorf("the formula is %d characters; at most %d are allowed", len(src), MaxExprLength)
	}
	p := &exprParser{src: src}
	n, err := p.sum()
	if err != nil {
		return "", err
	}
	if p.skip(); p.pos < len(p.src) {
		return "", p.fail("unexpected %q", p.src[p.pos])
	}
	return n.text, nil
}

// WrapTransitionExpr is the expression xfade is given for a canonical formula: the result is clamped to the pixel range,
// since xfade wraps a value outside it.
func WrapTransitionExpr(canonical string) string {
	return fmt.Sprintf("clip(%s,0,%d)", canonical, ExprValueMax)
}

func (p *exprParser) fail(format string, args ...any) error {
	return fmt.Errorf("column %d: %s", p.pos+1, fmt.Sprintf(format, args...))
}

func (p *exprParser) skip() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t') {
		p.pos++
	}
}

// make builds a node over its children and refuses the formula once it has too many nodes or is too tall.
func (p *exprParser) make(text string, divisorOK bool, children ...exprNode) (exprNode, error) {
	n := exprNode{text: text, height: 1, divisorOK: divisorOK}
	for _, c := range children {
		n.height = max(n.height, c.height+1)
	}
	p.nodes++
	switch {
	case n.height > MaxExprDepth:
		return n, p.fail("the formula is nested more than %d deep", MaxExprDepth)
	case p.nodes > MaxExprNodes:
		return n, p.fail("the formula has more than %d parts", MaxExprNodes)
	}
	return n, nil
}

// sum parses terms joined by + and -.
func (p *exprParser) sum() (exprNode, error) { return p.binary("+-", p.product) }

// product parses factors joined by * and /.
func (p *exprParser) product() (exprNode, error) { return p.binary("*/", p.factor) }

func (p *exprParser) binary(ops string, operand func() (exprNode, error)) (exprNode, error) {
	left, err := operand()
	if err != nil {
		return left, err
	}
	for {
		p.skip()
		if p.pos >= len(p.src) || !strings.ContainsRune(ops, rune(p.src[p.pos])) {
			return left, nil
		}
		op := p.src[p.pos]
		p.pos++
		right, err := operand()
		if err != nil {
			return left, err
		}
		if op == '/' && !right.divisorOK {
			return left, p.fail("a divisor must be W, H or a number of at least 1, so that the formula cannot divide by zero")
		}
		if left, err = p.make("("+left.text+string(op)+right.text+")", false, left, right); err != nil {
			return left, err
		}
	}
}

func (p *exprParser) factor() (exprNode, error) {
	p.skip()
	if p.pos >= len(p.src) {
		return exprNode{}, p.fail("the formula ends where a value is expected")
	}
	c := p.src[p.pos]
	switch {
	case c == '-':
		p.pos++
		n, err := p.factor()
		if err != nil {
			return n, err
		}
		return p.make("(-"+n.text+")", false, n)
	case c == '(':
		p.pos++
		n, err := p.sum()
		if err != nil {
			return n, err
		}
		if p.skip(); p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return n, p.fail("a bracket is not closed")
		}
		p.pos++
		n.divisorOK = false
		return n, nil
	case c >= '0' && c <= '9':
		return p.number()
	case isLetter(c):
		return p.word()
	}
	return exprNode{}, p.fail("unexpected %q; a formula has numbers, %s, the functions %s, and + - * / and brackets",
		c, strings.Join(ExprVars, " "), exprFuncNames())
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func (p *exprParser) number() (exprNode, error) {
	start := p.pos
	for p.pos < len(p.src) && (p.src[p.pos] >= '0' && p.src[p.pos] <= '9' || p.src[p.pos] == '.') {
		p.pos++
	}
	v, err := strconv.ParseFloat(p.src[start:p.pos], 64)
	if err != nil {
		return exprNode{}, p.fail("%q is not a number", p.src[start:p.pos])
	}
	if v > MaxExprNumber {
		return exprNode{}, p.fail("%s is over the largest number, %g", p.src[start:p.pos], MaxExprNumber)
	}
	if p.pos < len(p.src) && isLetter(p.src[p.pos]) {
		return exprNode{}, p.fail("a number is followed by letters; write a number alone, without an exponent")
	}
	return p.make(strconv.FormatFloat(v, 'f', -1, 64), v >= 1)
}

func (p *exprParser) word() (exprNode, error) {
	start := p.pos
	for p.pos < len(p.src) && (isLetter(p.src[p.pos]) || p.src[p.pos] >= '0' && p.src[p.pos] <= '9') {
		p.pos++
	}
	name := p.src[start:p.pos]
	if p.skip(); p.pos < len(p.src) && p.src[p.pos] == '(' {
		return p.call(name)
	}
	if !slices.Contains(ExprVars, name) {
		return exprNode{}, p.fail("%q is not a variable; use %s", name, strings.Join(ExprVars, ", "))
	}
	return p.make(name, name == "W" || name == "H")
}

func (p *exprParser) call(name string) (exprNode, error) {
	i := slices.IndexFunc(ExprFuncs, func(f ExprFunc) bool { return f.Name == name })
	if i < 0 {
		return exprNode{}, p.fail("%q is not a function a formula may call; use %s", name, exprFuncNames())
	}
	want := ExprFuncs[i].Args
	p.pos++ // the opening bracket
	var args []exprNode
	var texts []string
	for {
		a, err := p.sum()
		if err != nil {
			return a, err
		}
		args = append(args, a)
		texts = append(texts, a.text)
		if p.skip(); p.pos >= len(p.src) {
			return a, p.fail("the call of %s is not closed", name)
		}
		c := p.src[p.pos]
		if c != ')' && c != ',' {
			return a, p.fail("unexpected %q in the call of %s", c, name)
		}
		p.pos++
		if c == ')' {
			break
		}
	}
	if len(args) != want {
		return exprNode{}, p.fail("%s takes %d arguments, not %d", name, want, len(args))
	}
	return p.make(name+"("+strings.Join(texts, ",")+")", false, args...)
}

func exprFuncNames() string {
	names := make([]string, len(ExprFuncs))
	for i, f := range ExprFuncs {
		names[i] = f.Name
	}
	return strings.Join(names, ", ")
}
