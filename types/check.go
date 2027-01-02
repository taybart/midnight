package types

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Checking: calls, fields, and annotated values that are certainly wrong. What
// isn't known is `any`, which is never a problem, and neither is a value that
// could be right (one of a union's types is enough: it isn't known yet what an
// `if` makes of a variable).

// Problem is something wrong at Text[Start:End].
type Problem struct {
	Start, End int
	Rule       string
	Message    string
	// For a value that can be nil: what says that it isn't.
	Cast *Cast
}

// Cast is an edit that adds `as Type` after Text[Start:End]: Before and After go
// around it.
type Cast struct {
	Start, End          int
	Before, After, Type string
}

// The rules a Problem can be from.
const (
	RuleArguments = "arguments"     // how many a call has
	RuleType      = "type"          // a value of the wrong type
	RuleField     = "unknown-field" // a field that doesn't exist
	RuleMissing   = "missing-field"
	RuleTypeName  = "unknown-type" // the name of a type that doesn't exist
	RuleNil       = "nil"          // a value that can be nil, where it has to be there
	RuleReturn    = "return"       // how many values a function returns
	RuleMatch     = "match"        // a `match` without all the values there can be
	RuleConvert   = "conversion"   // arithmetic with a string
)

type checker struct {
	*File
	problems []Problem
	// Assigned to, instead of read.
	targets map[ast.Expr]bool
	// The value being checked is for a parameter with a default.
	nilIsFine bool
	// The fields a table being checked can be without, see Param.
	defaults map[string]bool
}

// Problems checks a file. Its World has to have Check set.
func (f *File) Problems() []Problem {
	c := &checker{File: f, targets: map[ast.Expr]bool{}}
	for _, a := range f.info.Assigns {
		c.targets[a.Target] = true
	}
	for _, call := range f.info.Calls {
		c.call(call)
	}
	for _, u := range f.flowOf().uses {
		c.nilUse(u)
	}
	for i := range f.info.Fields {
		c.fieldUse(&f.info.Fields[i])
	}
	for i := range f.info.Decls {
		d := &f.info.Decls[i]
		isWhole := d.Key == "" && d.Item == 0
		if d.Type != nil && d.Kind == parse.DeclValue && isWhole && d.Index < len(d.Values) {
			c.value(d.Values[d.Index], f.convert(d.Type), "'"+f.Symbols.Decls[i].Name+"'")
		}
	}
	for _, a := range f.info.Assigns {
		if a.Index >= len(a.Values) {
			continue
		}
		if ref, ok := f.info.Refs[a.Target]; ok {
			if i := f.Symbols.Refs[ref].Decl; i >= 0 {
				if d := f.info.Decls[i]; d.Type != nil && d.Key == "" && d.Item == 0 {
					c.value(a.Values[a.Index], f.convert(d.Type), "'"+f.Symbols.Decls[i].Name+"'")
				}
			}
		} else if ref := c.fieldOf(a.Target); ref != nil {
			if m := Find(f.expr(ref.Object), ref.Name); m != nil && m.value.isDeclared {
				c.value(a.Values[a.Index], m.Type(), "'"+ref.Name+"'")
			}
		}
	}
	for _, class := range f.info.Classes {
		for _, m := range class.Members {
			if m.Type != nil && m.Value != nil {
				c.value(m.Value, f.convert(m.Type), "'"+m.Name+"'")
			}
		}
	}
	for fn, info := range f.info.Funcs {
		c.returns(fn, info)
	}
	for i := range f.info.Operators {
		c.operator(&f.info.Operators[i])
	}
	for i := range f.info.Matches {
		c.match(&f.info.Matches[i])
	}
	for i := range f.info.Elements {
		c.element(&f.info.Elements[i])
	}
	for i := range f.info.TypeNames {
		c.typeName(&f.info.TypeNames[i])
	}
	for _, pair := range f.info.Compares {
		c.compare(pair[0], pair[1])
	}
	slices.SortStableFunc(c.problems, func(a, b Problem) int {
		return cmp.Or(a.Start-b.Start, a.End-b.End, strings.Compare(a.Message, b.Message))
	})
	return slices.CompactFunc(c.problems, func(a, b Problem) bool {
		return a.Start == b.Start && a.End == b.End && a.Message == b.Message
	})
}

func (c *checker) report(start, end int, rule, format string, args ...any) {
	if end > start {
		c.problems = append(c.problems, Problem{Start: start, End: end, Rule: rule, Message: fmt.Sprintf(format, args...)})
	}
}

// at reports a problem with an expression.
func (c *checker) at(e ast.Expr, rule, format string, args ...any) {
	if span, ok := c.info.Spans[e]; ok {
		c.report(span[0], span[1], rule, format, args...)
	}
}

func isAny(t Type) bool {
	switch t := expand(t).(type) {
	case *Basic:
		return t.Name == "any" || t.Name == "unknown"
	case *Var:
		return true
	case nil:
		return true
	}
	return false
}

/* Calls {{{ */

// called returns the only function a call can be of, or nil.
func (c *checker) called(call *ast.FuncCallExpr) *Func {
	if call.Receiver != nil {
		return onlyFunc(c.field(c.expr(call.Receiver), call.Method))
	}
	return onlyFunc(c.expr(call.Func))
}

// onlyFunc returns the function that t is, or nil when it could be something else.
func onlyFunc(t Type) *Func {
	var fn *Func
	for _, part := range partsOf(withoutNil(t)) {
		f, ok := expand(part).(*Func)
		if !ok || fn != nil {
			return nil
		}
		fn = f
	}
	return fn
}

func (c *checker) call(call *ast.FuncCallExpr) {
	if call.Element {
		return
	}
	fn := c.called(call)
	if fn == nil || fn.HasOverloads {
		return
	}
	name := c.callName(call)
	shift := 0 // the parameter of the first argument
	if call.Receiver != nil {
		shift = 1
	}
	if fn.HasSelf {
		shift--
	}

	args := call.Args
	isExact := true // (`f(g())` can pass any number)
	if n := len(args); n > 0 {
		_, isMultiple := c.multiple(args[n-1])
		isExact = !isMultiple
	}
	if fn.HasSelf && call.Receiver == nil {
		if len(args) == 0 {
			c.callProblem(call, "%s needs `self`: call it with `:`", name)
		}
	} else if call.Receiver != nil && !fn.HasSelf && fn.Vararg == nil && c.isStaticCall(call, fn) {
		c.callProblem(call, "%s doesn't take `self`: call it with `.`", name)
		return
	}

	want := len(fn.Params) - shift
	if fn.Vararg == nil && len(args) > want && (isExact || len(args) > want+1) {
		first := args[max(want, 0)]
		start, end := c.info.Spans[first][0], c.info.Spans[args[len(args)-1]][1]
		c.report(start, end, RuleArguments, "%s takes %s, but got %d", name, countArguments(fn, want), len(args))
	}
	if isExact {
		for i := max(len(args)+shift, 0); i < len(fn.Params); i++ {
			if p := fn.Params[i]; !p.HasDefault && !p.IsInferred && !acceptsNil(p.Type) {
				c.callProblem(call, "%s is missing an argument: '%s' (%s)", name, p.Name, p.Type)
				break
			}
		}
	}

	var vars map[string]Type
	if len(fn.TypeParams) > 0 {
		vars = c.arguments(call, fn, shift, -1)
	}
	for i, arg := range args {
		at := i + shift
		if at < 0 {
			continue
		}
		if r, ok := c.multiple(arg); ok && i == len(args)-1 && len(r.list) == 0 { // (it can be nothing)
			continue
		}
		t, what := fn.Vararg, "an argument"
		if at < len(fn.Params) {
			p := fn.Params[at]
			if p.IsInferred {
				continue
			}
			if t = p.Type; p.HasDefault && c.expr(arg) == Type(Nil) {
				continue
			}
			if p.Name != "" {
				what = "'" + p.Name + "'"
			}
		}
		if t == nil {
			break
		}
		if vars != nil {
			t = bind(t, vars)
		}
		if at < len(fn.Params) {
			c.nilIsFine, c.defaults = fn.Params[at].HasDefault, fn.Params[at].defaults
		}
		c.value(arg, t, what)
		c.nilIsFine, c.defaults = false, nil
	}
}

// isStaticCall checks for `Class:f()`, or any call with `:` of a function that
// can't take what it's called on.
func (c *checker) isStaticCall(call *ast.FuncCallExpr, fn *Func) bool {
	if len(fn.Params) == 0 {
		return true
	}
	_, isClass := c.expr(call.Receiver).(*ClassTable)
	return isClass || !fn.Params[0].IsInferred && !canBe(c.expr(call.Receiver), fn.Params[0].Type, 0)
}

func countArguments(fn *Func, n int) string {
	least := 0
	for i, p := range fn.Params[len(fn.Params)-max(n, 0):] {
		if !p.HasDefault && !p.IsInferred && !acceptsNil(p.Type) {
			least = i + 1
		}
	}
	s := "no arguments"
	if n == 1 {
		s = "1 argument"
	} else if n > 1 {
		s = fmt.Sprintf("%d arguments", n)
	}
	if n > 0 && least < n {
		return "at most " + s
	}
	return s
}

func acceptsNil(t Type) bool {
	return isAny(t) || slices.ContainsFunc(partsOf(t), func(t Type) bool { return t == Type(Nil) || isAny(t) })
}

func (c *checker) callName(call *ast.FuncCallExpr) string {
	if call.Receiver != nil {
		return "'" + call.Method + "'"
	}
	switch fn := call.Func.(type) {
	case *ast.IdentExpr:
		return "'" + fn.Value + "'"
	case *ast.AttrGetExpr:
		if key, ok := fn.Key.(*ast.StringExpr); ok {
			return "'" + key.Value + "'"
		}
	}
	return "this function"
}

// callProblem reports a problem at the name of what's called.
func (c *checker) callProblem(call *ast.FuncCallExpr, format string, args ...any) {
	c.atCall(call, RuleArguments, format, args...)
}

func (c *checker) atCall(call *ast.FuncCallExpr, rule, format string, args ...any) {
	e := call.Func
	if call.Receiver != nil {
		e = call
	}
	if at := c.fieldOf(e); at != nil {
		c.report(at.Start, at.End, rule, format, args...)
	} else if ref, ok := c.info.Refs[e]; ok {
		r := c.Symbols.Refs[ref]
		c.report(r.Start, r.End, rule, format, args...)
	} else {
		c.at(call, rule, format, args...)
	}
}

// fieldOf returns the field that e gets, or nil. (An expression can also be the
// value of a key.)
func (c *checker) fieldOf(e ast.Expr) *parse.FieldRef {
	for i := range c.info.Fields {
		ref := &c.info.Fields[i]
		if _, isKey := ref.Object.(*ast.TableExpr); ref.Expr == e && !isKey {
			return ref
		}
	}
	return nil
}

/* }}} */

/* Fields {{{ */

// fieldUse checks that `object.name` exists.
func (c *checker) fieldUse(ref *parse.FieldRef) {
	if _, isKey := ref.Object.(*ast.TableExpr); isKey {
		return
	}
	t := withoutNil(c.expr(ref.Object))
	parts := partsOf(t)
	for _, part := range parts {
		if Find(part, ref.Name) != nil || !c.isClosed(part, ref.Object) {
			return
		}
		// (a class can be given fields, by any file)
		if table, ok := expand(part).(*Table); c.targets[ref.Expr] && (!ok || table.isClass || table.inferred) {
			return
		}
	}
	of := t.String()
	if table, ok := expand(t).(*Table); ok && table.inferred || c.isModule(ref.Object) {
		of = dottedName(ref.Object)
	}
	c.report(ref.Start, ref.End, RuleField, "no field '%s' in %s%s", ref.Name, of, suggest(ref.Name, Members(t)))
}

// dottedName returns a variable or its fields as source: `vim.api`.
func dottedName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.IdentExpr:
		return "'" + e.Value + "'"
	case *ast.AttrGetExpr:
		if key, ok := e.Key.(*ast.StringExpr); ok {
			return strings.TrimSuffix(dottedName(e.Object), "'") + "." + key.Value + "'"
		}
	}
	return "this table"
}

// isClosed reports whether t, the type of e (or nil), only has the fields that
// are known.
func (c *checker) isClosed(t Type, e ast.Expr) bool {
	switch t := expand(t).(type) {
	case *Basic:
		return t == String || t == Number || t == Boolean
	case *Literal:
		return true
	case *Table:
		// (definition files have everything, and a file can still add to its own tables)
		isLibrary := t.world != nil && t.world.Library != nil && t.world == t.world.Library.world
		if t.inferred && !isLibrary && !c.isModule(e) {
			return false
		}
		if t.inferred && slices.ContainsFunc(t.items, func(item tableItem) bool { return item.key != nil }) {
			return false
		}
		if t.valueFor(String) != nil && t.Key != Type(Number) {
			return false
		}
		return t.parent == nil || t.isClass && !slices.ContainsFunc(partsOf(t.parent()), func(t Type) bool { return !c.isClosed(t, nil) })
	case *ClassTable:
		return isClosedClass(t.Class, 0)
	case *Instance:
		return isClosedClass(t.Class, 0)
	}
	return false
}

func isClosedClass(class *Class, depth int) bool {
	if class.isOpen || depth > 10 || slices.ContainsFunc(class.Members, func(m *Member) bool { return m.Name == "__index" }) {
		return false
	}
	if class.parent == nil {
		return true
	}
	parent, ok := expand(class.parent()).(*ClassTable)
	return ok && isClosedClass(parent.Class, depth+1)
}

// isModule reports whether e is a module, whose file was read to the end.
func (c *checker) isModule(e ast.Expr) bool {
	ref, ok := c.info.Refs[e]
	if !ok || c.Symbols.Refs[ref].Decl < 0 {
		return false
	}
	d := c.Symbols.Decls[c.Symbols.Refs[ref].Decl]
	if d.Require == "" || d.Key != "" {
		return false
	}
	m := c.module(d.Require)
	return m != nil && !m.IsBroken
}

// suggest returns ` (did you mean 'x'?)` for a name like one of members, or "".
func suggest(name string, members []*Member) string {
	best, distance := "", min(len(name)/3+1, 3)
	for _, m := range members {
		if d := editDistance(name, m.Name); d*2 <= len(name) && (d < distance || d == distance && best == "") {
			best, distance = m.Name, d
		}
	}
	if best == "" {
		return ""
	}
	return " (did you mean '" + best + "'?)"
}

func editDistance(a, b string) int {
	if strings.EqualFold(a, b) {
		return 0
	}
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			d := diagonal
			if a[i-1] != b[j-1] {
				d = 1 + min(diagonal, row[j], row[j-1])
			}
			diagonal, row[j] = row[j], d
		}
	}
	return row[len(b)]
}

/* }}} */
