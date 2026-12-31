package types

import (
	"slices"
	"strconv"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Whether operators can be used on their operands.

// The metamethod of each operator. (The bit operators don't have one.)
var metamethods = map[string]string{
	"+": "__add", "-": "__sub", "*": "__mul", "/": "__div", "//": "__div", "%": "__mod", "^": "__pow",
	"..": "__concat", "<": "__lt", ">": "__lt", "<=": "__le", ">=": "__le",
}

// operandKind is what an operand is for an operator.
type operandKind int

const (
	operandUnknown operandKind = iota // or it has a metamethod
	operandWrong
	operandNil
	operandNumber
	operandNumeric // a string that's a number
	operandString
)

func (c *checker) operandKind(t Type, meta string) operandKind {
	if isAny(t) {
		return operandUnknown
	}
	switch t := expand(t).(type) {
	case *Basic:
		switch t {
		case Number:
			return operandNumber
		case String:
			return operandString
		case Nil:
			return operandNil
		case Boolean:
			return operandWrong
		}
	case *Literal:
		switch t.base() {
		case Number:
			return operandNumber
		case Boolean:
			return operandWrong
		}
		if isNumeric(t.Value) {
			return operandNumeric
		}
		return operandString
	case *Func:
		return operandWrong
	case *Table:
		// (a table made here could be given a metatable)
		if !t.inferred && !t.isClass && (meta == "" || Find(t, meta) == nil) {
			return operandWrong
		}
	case *Instance:
		if isClosedClass(t.Class, 0) && (meta == "" || Find(t, meta) == nil) {
			return operandWrong
		}
	}
	return operandUnknown
}

// isNumeric reports whether Lua can convert a string to a number.
func isNumeric(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(strings.TrimLeft(s, "+-"), "0x") {
		_, err := strconv.ParseInt(s, 0, 64)
		return err == nil
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// kinds returns what an operand can be, except nil. It's nil if any of it isn't known.
func (c *checker) kinds(e ast.Expr, meta string) []operandKind {
	if _, ok := e.(*ast.TableExpr); ok && c.info.Casts[e] == nil && c.info.Classes[e] == nil {
		return []operandKind{operandWrong}
	}
	var kinds []operandKind
	for _, part := range partsOf(c.literalType(e)) {
		switch kind := c.operandKind(part, meta); kind {
		case operandUnknown:
			return nil
		case operandNil:
			if _, ok := e.(*ast.NilExpr); ok {
				return []operandKind{operandWrong}
			}
		default:
			kinds = append(kinds, kind)
		}
	}
	return kinds
}

func (c *checker) operator(op *parse.OperatorInfo) {
	if op.Op == "#" {
		c.lengthOf(op.Rhs)
		return
	}
	operands := []ast.Expr{op.Rhs}
	if op.Lhs != nil {
		operands = []ast.Expr{op.Lhs, op.Rhs}
	}
	meta := metamethods[op.Op]
	if op.Lhs == nil {
		meta = "__unm"
	}
	kinds := make([][]operandKind, len(operands))
	isKnown := true // (or the other one can have the metamethod)
	for i, e := range operands {
		kinds[i] = c.kinds(e, meta)
		isKnown = isKnown && kinds[i] != nil
	}

	switch {
	case !isKnown:
	case strings.HasPrefix(meta, "__l"):
		c.order(op, kinds[0], kinds[1])
	default:
		for i, e := range operands {
			c.operand(op.Op, e, kinds[i])
		}
	}
	for i, e := range operands {
		// (tonumber() takes nil too, so fixing the conversion is enough)
		isReported := slices.ContainsFunc(c.problems, func(p Problem) bool {
			return p.Rule == RuleConvert && [2]int{p.Start, p.End} == c.info.Spans[e]
		})
		if !isReported && c.canBeNil(e) && !c.isToNumber(e) {
			n := len(c.problems)
			c.atNil(e, func() { c.at(e, RuleNil, "%s, but it's used with '%s'", c.nilName(e), op.Op) }, true)
			if op.IsAssign && i == 0 && len(c.problems) > n {
				c.problems[n].Cast = nil
			}
		}
	}
}

// isToNumber checks for what `tonumber` returned. It's nil for a string that isn't a
// number, but it's mostly used on one that's known to be (ex. it matched `%d+`).
func (c *checker) isToNumber(e ast.Expr) bool {
	if call, ok := e.(*ast.FuncCallExpr); ok {
		return isGlobalCall(call, "tonumber")
	}
	if c.info.Casts[e] != nil {
		return false
	}
	known := c.flowOf().facts[e]
	for known != nil && known.prev != nil && known.kind != factEither {
		known = known.prev
	}
	var value ast.Expr
	if known != nil && known.kind == factAssigned && known.index < len(known.values) {
		value = known.values[known.index]
	} else if ref, ok := c.info.Refs[e]; ok && known == nil {
		// (a value with an `if` in it is lowered to another one, so there's no fact)
		if i := c.Symbols.Refs[ref].Decl; i >= 0 && len(c.assigned[i]) == 0 {
			if d := &c.info.Decls[i]; d.Kind == parse.DeclValue && d.Key == "" && d.Item == 0 && d.Index < len(d.Values) {
				value = d.Values[d.Index]
			}
		}
	}
	call, ok := value.(*ast.FuncCallExpr)
	return ok && isGlobalCall(call, "tonumber")
}

func (c *checker) nilName(e ast.Expr) string {
	if call, ok := e.(*ast.FuncCallExpr); ok {
		return c.callName(call) + " can return nil here"
	} else if name := dottedName(e); strings.HasPrefix(name, "'") {
		return name + " can be nil"
	}
	return "this can be nil"
}

// operand checks an operand of arithmetic or `..`.
func (c *checker) operand(op string, e ast.Expr, kinds []operandKind) {
	all := func(want ...operandKind) bool {
		return len(kinds) > 0 && !slices.ContainsFunc(kinds, func(kind operandKind) bool { return !slices.Contains(want, kind) })
	}
	t := c.literalType(e)
	_, isLiteral := t.(*Literal)
	switch {
	case all(operandWrong) && op == ".." && luaType(withoutNil(t)) == "boolean":
		c.at(e, RuleType, "can't use '..' on %s: use tostring()", t)
	case all(operandWrong), op != ".." && isLiteral && all(operandString):
		c.at(e, RuleType, "can't use '%s' on %s", op, c.described(e, t))
	case op != ".." && all(operandString, operandNumeric):
		c.at(e, RuleConvert, "'%s' converts this string to a number every time: use tonumber()", op)
	}
}

func (c *checker) described(e ast.Expr, t Type) string {
	if _, ok := e.(*ast.TableExpr); ok {
		return "a table"
	}
	return t.String()
}

// order checks `<` and the others like it: both have to be numbers, or strings.
func (c *checker) order(op *parse.OperatorInfo, a, b []operandKind) {
	isString := func(kind operandKind) bool { return kind == operandString || kind == operandNumeric }
	for i, kinds := range [][]operandKind{a, b} {
		if len(kinds) == 0 { // (only nil)
			return
		}
		if !slices.ContainsFunc(kinds, func(kind operandKind) bool { return kind != operandWrong }) {
			e := []ast.Expr{op.Lhs, op.Rhs}[i]
			c.at(e, RuleType, "can't use '%s' on %s", op.Op, c.described(e, c.literalType(e)))
			return
		}
	}
	for _, x := range a {
		for _, y := range b {
			if x != operandWrong && y != operandWrong && isString(x) == isString(y) {
				return
			}
		}
	}
	lhs, rhs := c.info.Spans[op.Lhs], c.info.Spans[op.Rhs]
	c.report(lhs[0], rhs[1], RuleType, "can't compare %s with %s", c.literalType(op.Lhs), c.literalType(op.Rhs))
}

func (c *checker) lengthOf(e ast.Expr) {
	t := c.expr(e)
	if c.canBeNil(e) {
		c.atNil(e, func() { c.at(e, RuleNil, "%s, but it's used with '#'", c.nilName(e)) }, true)
	}
	if !slices.ContainsFunc(partsOf(t), func(t Type) bool {
		is := luaType(t)
		return is != "number" && is != "boolean" && is != "function"
	}) {
		c.at(e, RuleType, "can't use '#' on %s", t)
	}
}

// compare checks that the values of `a == b` can be the same. (Not nil: checking for it
// is fine even when a type says that it can't be.)
func (c *checker) compare(a, b ast.Expr) {
	ta, tb := withoutNil(c.literalType(a)), withoutNil(c.literalType(b))
	if ta == Type(Nil) || tb == Type(Nil) || canBe(ta, tb, 0) || canBe(tb, ta, 0) {
		return
	}
	if luaType(ta) == "boolean" || luaType(tb) == "boolean" {
		return // (`ok == true || ok == 0`, for more than one version of Lua)
	}
	e := b
	if literalOf(b) == nil && literalOf(a) != nil {
		e, ta, tb = a, tb, ta
	}
	c.at(e, RuleType, "this is never equal: %s can't be %s", ta, tb)
}
