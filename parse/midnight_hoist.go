package parse

import (
	"strings"

	"github.com/taybart/midnight/ast"
)

// Hoisting: if / match / catch expressions (see lowerableExpr) that are inside
// of another expression are lowered to statements before it, so they don't need
// a function:
//
//	f(x, if c { a } else { b })
//
//	local tmp
//	if c then tmp = a else tmp = b end
//	f(x, tmp)
//
// A function made in a loop allocates each time, and LuaJIT can't compile the
// loop at all.
//
// The order things are evaluated in is kept: what comes before a hoisted
// expression is saved to a local first, when it matters (see list). `&&` and
// `||` with one on their right side become an if statement, so it still only runs
// when it's needed.
//
// They stay in a function when:
//
//   - they're the condition of a repeat loop (it can see the body's locals,
//     and `continue` jumps to it).
//   - they're next to a spread (`<a {...props} b={if ...}>`), which is lowered
//     to a function itself.
//   - it would take too many locals (Lua allows 200 in a function).
//
// A catch whose handler exits isn't hoisted from inside of an expression
// either: that's an error, see checkExitingCatches.

const (
	// The most locals hoisting adds for one statement.
	midnightMaxHoisted = 40
	// The most locals in scope in a function (and expressions in one list, since
	// each takes a register) for hoisting to add any.
	midnightMaxLocals = 140
)

type midnightHoister struct {
	p     *midnightParser
	stmts []ast.Stmt
	count int // locals added
}

// hoistExprs hoists out of exprs, which are evaluated in order. It returns the
// statements to run first, and the expressions to use instead (exprs isn't
// changed, since an expression can be lowered more than once).
//
// The statements declare locals (counted in p.hoisted until the end of the
// statement being parsed), so they need a block of their own, or to be followed
// by keepHoisted.
func (p *midnightParser) hoistExprs(exprs []ast.Expr) ([]ast.Stmt, []ast.Expr) {
	if len(p.lowered) == 0 {
		return nil, exprs
	}
	h := &midnightHoister{p: p}
	has := false
	for _, expr := range exprs {
		has = has || h.has(expr)
	}
	if !has {
		return nil, exprs
	}

	old := p.hoisted
	out := h.list(exprs)
	if h.count > midnightMaxHoisted || p.localCount() > midnightMaxLocals {
		p.hoisted = old
		return nil, exprs
	}
	return h.stmts, out
}

// hoistExpr is hoistExprs for one expression.
func (p *midnightParser) hoistExpr(expr ast.Expr) ([]ast.Stmt, ast.Expr) {
	stmts, exprs := p.hoistExprs([]ast.Expr{expr})
	return stmts, exprs[0]
}

// hoistValues hoists out of the values of a declaration or assignment. When the
// first is an if / match / catch expression it's always hoisted, since a catch
// there can exit (see hoistCond).
func (p *midnightParser) hoistValues(exprs []ast.Expr, line int) ([]ast.Stmt, []ast.Expr) {
	exprs = append([]ast.Expr{}, exprs...)
	first := p.hoistCond(exprs, line)
	rest, exprs := p.hoistExprs(exprs)
	return append(first, rest...), exprs
}

// hoistAssignment hoists out of the targets (replacing them in lhs) and values of
// an assignment. What the targets evaluate (`f()` in `f().x = ...`) still runs
// before the values.
func (p *midnightParser) hoistAssignment(lhs, exprs []ast.Expr, line int) ([]ast.Stmt, []ast.Expr) {
	h := &midnightHoister{p: p}
	quiet := true
	for _, expr := range exprs {
		quiet = quiet && h.quiet(expr)
	}
	values, exprs := p.hoistValues(exprs, line)

	operands := []ast.Expr{}
	for _, target := range lhs {
		operands = append(operands, midnightOperands(target)...)
	}
	stmts, operands := p.hoistExprs(operands)
	operands = append([]ast.Expr{}, operands...)
	if len(values) > 0 {
		for i, operand := range operands {
			_, isName := operand.(*ast.IdentExpr)
			if !isName && !h.fixed(operand) && !(quiet && h.quiet(operand)) {
				operands[i] = h.local(operand, line)
			}
		}
	}

	i := 0
	for j, target := range lhs {
		n := len(midnightOperands(target))
		if n > 0 {
			lhs[j] = midnightWithOperands(target, operands[i:i+n])
		}
		i += n
	}
	return append(append(stmts, h.stmts...), values...), exprs
}

// keepHoisted is for hoisted statements that can't have a block of their own,
// since a declaration of n names with values exprs follows them. It keeps them
// from leaving more than n locals in scope.
func (p *midnightParser) keepHoisted(stmts []ast.Stmt, exprs []ast.Expr, n, line int) ([]ast.Stmt, []ast.Expr) {
	locals := []string{}
	for _, stmt := range stmts {
		if local, ok := stmt.(*ast.LocalAssignStmt); ok {
			locals = append(locals, local.Names...)
		}
	}
	if len(locals) > n {
		// local a, b; do <stmts> a, b = <exprs> end
		locals = make([]string, n)
		lhs, values := make([]ast.Expr, n), make([]ast.Expr, n)
		for i := range locals {
			locals[i] = p.newTmpName()
			lhs[i], values[i] = midnightIdent(locals[i], line), midnightIdent(locals[i], line)
		}
		assign := midnightLine(&ast.AssignStmt{Lhs: lhs, Rhs: exprs}, line)
		stmts = []ast.Stmt{midnightLocal(locals, nil, line), p.hoistBlock(stmts, assign, line)}
		exprs = values
	}
	for _, name := range locals {
		p.declare(name, midnightScopeLocal)
	}
	return stmts, exprs
}

// hoistBlock is stmt after the statements hoisted out of it, in a block for
// their locals (or just stmt, if there are none).
func (p *midnightParser) hoistBlock(hoisted []ast.Stmt, stmt ast.Stmt, line int) ast.Stmt {
	if len(hoisted) == 0 {
		return stmt
	}
	return p.closed(midnightLine(&ast.DoBlockStmt{Stmts: append(hoisted, stmt)}, line))
}

// localCount is (at least) how many locals are in scope in the function being
// parsed.
func (p *midnightParser) localCount() int {
	n := p.hoisted
	for _, scope := range p.scopes[p.functionScope:] {
		n += len(scope)
	}
	return n
}

// has checks for an expression to hoist in expr.
func (h *midnightHoister) has(expr ast.Expr) bool {
	if expr == nil {
		return false
	}
	if l, ok := h.p.lowered[expr]; ok {
		c, isCatch := l.(*midnightCatch)
		return !isCatch || c.value != nil
	}
	for _, sub := range midnightOperands(expr) {
		if h.has(sub) {
			return true
		}
	}
	return false
}

// quiet checks that evaluating expr doesn't call anything, so it can't change
// what another expression evaluates to. Two quiet expressions can be evaluated
// in either order. (Metamethods aren't considered: `a.b` could be a call with side
// effects, but only code that relies on both that and the order would notice.)
func (h *midnightHoister) quiet(expr ast.Expr) bool {
	if expr == nil {
		return true
	}
	if l, ok := h.p.lowered[expr]; ok {
		cond, ok := l.(*midnightCond)
		if !ok || !h.quiet(cond.subject) || !h.quiet(cond.fallback) {
			return false
		}
		for _, arm := range cond.arms {
			if !h.quiet(arm.condition) || !h.quiet(arm.value) {
				return false
			}
		}
		return true
	}
	if _, ok := expr.(*ast.FuncCallExpr); ok {
		return false
	}
	for _, sub := range midnightOperands(expr) {
		if !h.quiet(sub) {
			return false
		}
	}
	return true
}

// fixed checks for an expression that's the same whenever it's evaluated: a
// constant, or a temporary (they're only set where they're made).
func (h *midnightHoister) fixed(expr ast.Expr) bool {
	switch ex := expr.(type) {
	case ast.ConstExpr:
		return true
	case *ast.IdentExpr:
		return strings.HasPrefix(ex.Value, "(")
	}
	return false
}

// builtin checks for a global function (`print`), or one in a global table
// (`string.format`). Called functions like these aren't saved to a local, which
// would only make the output (and its error messages) worse.
func (h *midnightHoister) builtin(expr ast.Expr) bool {
	if attr, ok := expr.(*ast.AttrGetExpr); ok {
		if _, ok := attr.Key.(*ast.StringExpr); !ok {
			return false
		}
		expr = attr.Object
	}
	ident, ok := expr.(*ast.IdentExpr)
	return ok && h.p.lookup(ident.Value) == ""
}

// list hoists out of exprs, which are evaluated in order. The expressions
// before the last one with something to hoist now run after it, so they're saved
// to locals first, unless that makes no difference (they're quiet, and so is
// everything they'd be moved past).
func (h *midnightHoister) list(exprs []ast.Expr) []ast.Expr {
	last := -1
	for i, expr := range exprs {
		if h.has(expr) {
			last = i
		}
	}
	if last < 0 {
		return exprs
	}
	if len(exprs) > midnightMaxLocals {
		h.count = midnightMaxHoisted + 1 // (each takes a register: give up)
		return exprs
	}

	save := make([]bool, last+1)
	quiet := h.quiet(exprs[last])
	for i := last - 1; i >= 0; i-- {
		q := h.quiet(exprs[i])
		save[i] = !q || !quiet
		quiet = quiet && q
	}

	out := append([]ast.Expr{}, exprs...)
	for i := 0; i <= last; i++ {
		if out[i] == nil {
			continue
		}
		out[i] = h.expr(out[i])
		if save[i] && !h.fixed(out[i]) {
			out[i] = h.local(out[i], out[i].Line())
		}
	}
	return out
}

// local declares a temporary local with value (or none, if it's nil).
func (h *midnightHoister) local(value ast.Expr, line int) *ast.IdentExpr {
	var values []ast.Expr
	if value != nil {
		values = []ast.Expr{value}
	}
	name := h.p.newTmpName()
	h.count++
	h.p.hoisted++
	h.stmts = append(h.stmts, midnightLocal([]string{name}, values, line))
	return midnightIdent(name, line)
}

// expr hoists out of expr, returning what to use instead.
func (h *midnightHoister) expr(expr ast.Expr) ast.Expr {
	if !h.has(expr) {
		return expr
	}
	line := expr.Line()

	if l, ok := h.p.lowered[expr]; ok {
		tmp := h.local(nil, line)
		// (not in the enclosing function as far as a catch that exits is
		// concerned, since this could still be given up on)
		old := h.p.hoisting
		h.p.hoisting = false
		h.stmts = append(h.stmts, l.lower(h.p, func(value ast.Expr, line int) ast.Stmt {
			return midnightAssign(midnightIdent(tmp.Value, line), value, line)
		})...)
		h.p.hoisting = old
		return tmp
	}

	if ex, ok := expr.(*ast.LogicalOpExpr); ok && h.has(ex.Rhs) {
		// local tmp = lhs; if tmp then tmp = rhs end
		tmp := h.local(h.expr(ex.Lhs), line)
		assign := h.p.lowerValue(ex.Rhs, line, func(value ast.Expr, line int) ast.Stmt {
			return midnightAssign(midnightIdent(tmp.Value, line), value, line)
		})
		var condition ast.Expr = midnightIdent(tmp.Value, line)
		if ex.Operator == "or" {
			condition = midnightLine(&ast.UnaryNotOpExpr{Expr: condition}, line)
		}
		h.stmts = append(h.stmts, midnightLine(&ast.IfStmt{Condition: condition, Then: assign, Else: []ast.Stmt{}}, line))
		return tmp
	}

	operands := midnightOperands(expr)
	if call, ok := expr.(*ast.FuncCallExpr); ok && call.Receiver == nil && h.builtin(call.Func) {
		return midnightWithOperands(expr, append([]ast.Expr{call.Func}, h.list(operands[1:])...))
	}
	if h.readsLate(expr, operands[0]) {
		return midnightWithOperands(expr, append([]ast.Expr{operands[0]}, h.list(operands[1:])...))
	}
	return midnightWithOperands(expr, h.list(operands))
}

// readsLate checks for a local that's the first operand of an operator (or is
// indexed). Lua doesn't copy those, so it sees changes the other operand makes:
// `x + f()` is the x after f. That's kept when f() is hoisted.
func (h *midnightHoister) readsLate(expr, operand ast.Expr) bool {
	switch expr.(type) {
	case *ast.ArithmeticOpExpr, *ast.RelationalOpExpr, *ast.AttrGetExpr:
	default:
		return false
	}
	ident, ok := operand.(*ast.IdentExpr)
	if !ok {
		return false
	}
	for _, scope := range h.p.scopes[h.p.functionScope:] {
		if scope[ident.Value] == midnightScopeLocal {
			return true
		}
	}
	return false
}

// midnightOperands returns the expressions in expr, in the order they're
// evaluated (nil for a table field without a key). A function's body isn't one.
func midnightOperands(expr ast.Expr) []ast.Expr {
	switch ex := expr.(type) {
	case *ast.AttrGetExpr:
		return []ast.Expr{ex.Object, ex.Key}
	case *ast.TableExpr:
		operands := make([]ast.Expr, 0, 2*len(ex.Fields))
		for _, field := range ex.Fields {
			operands = append(operands, field.Key, field.Value)
		}
		return operands
	case *ast.FuncCallExpr:
		fn := ex.Func
		if ex.Receiver != nil {
			fn = ex.Receiver
		}
		return append([]ast.Expr{fn}, ex.Args...)
	case *ast.LogicalOpExpr:
		return []ast.Expr{ex.Lhs, ex.Rhs}
	case *ast.RelationalOpExpr:
		return []ast.Expr{ex.Lhs, ex.Rhs}
	case *ast.StringConcatOpExpr:
		return []ast.Expr{ex.Lhs, ex.Rhs}
	case *ast.ArithmeticOpExpr:
		return []ast.Expr{ex.Lhs, ex.Rhs}
	case *ast.UnaryMinusOpExpr:
		return []ast.Expr{ex.Expr}
	case *ast.UnaryNotOpExpr:
		return []ast.Expr{ex.Expr}
	case *ast.UnaryLenOpExpr:
		return []ast.Expr{ex.Expr}
	}
	return nil
}

// midnightWithOperands returns a copy of expr with other operands (as many as
// midnightOperands returns).
func midnightWithOperands(expr ast.Expr, operands []ast.Expr) ast.Expr {
	switch ex := expr.(type) {
	case *ast.AttrGetExpr:
		c := *ex
		c.Object, c.Key = operands[0], operands[1]
		return &c
	case *ast.TableExpr:
		c := *ex
		c.Fields = make([]*ast.Field, len(ex.Fields))
		for i := range c.Fields {
			c.Fields[i] = &ast.Field{Key: operands[2*i], Value: operands[2*i+1]}
		}
		return &c
	case *ast.FuncCallExpr:
		c := *ex
		if c.Receiver != nil {
			c.Receiver = operands[0]
		} else {
			c.Func = operands[0]
		}
		c.Args = operands[1:]
		return &c
	case *ast.LogicalOpExpr:
		c := *ex
		c.Lhs, c.Rhs = operands[0], operands[1]
		return &c
	case *ast.RelationalOpExpr:
		c := *ex
		c.Lhs, c.Rhs = operands[0], operands[1]
		return &c
	case *ast.StringConcatOpExpr:
		c := *ex
		c.Lhs, c.Rhs = operands[0], operands[1]
		return &c
	case *ast.ArithmeticOpExpr:
		c := *ex
		c.Lhs, c.Rhs = operands[0], operands[1]
		return &c
	case *ast.UnaryMinusOpExpr:
		c := *ex
		c.Expr = operands[0]
		return &c
	case *ast.UnaryNotOpExpr:
		c := *ex
		c.Expr = operands[0]
		return &c
	case *ast.UnaryLenOpExpr:
		c := *ex
		c.Expr = operands[0]
		return &c
	}
	return expr
}
