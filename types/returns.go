package types

import (
	"fmt"
	"slices"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Whether functions return what they say.

func (c *checker) returns(fn *ast.FunctionExpr, info *parse.FuncInfo) {
	if info.Return == nil {
		return
	}
	want := c.convertReturns(info.Return)
	for _, exprs := range info.Returns {
		c.returned(exprs, want, info)
	}
	// (one without a body is only there to be overridden)
	if missing := missingReturn(want, 0); missing != nil && len(fn.Stmts) > 0 && c.canEnd(fn) {
		if len(info.Returns) == 0 {
			c.report(info.ReturnStart, info.ReturnEnd, RuleReturn, "this should return %s, but it doesn't return anything", missing)
		} else {
			c.report(info.ReturnStart, info.ReturnEnd, RuleReturn, "this should return %s, but it can end without a return", missing)
		}
	}
}

// returned checks one `return`.
func (c *checker) returned(exprs []ast.Expr, want returns, info *parse.FuncInfo) {
	what := func(i int) string {
		if len(want.list) > 1 {
			return fmt.Sprintf("return value %d", i+1)
		}
		return "the return value"
	}
	if len(exprs) == 0 {
		return // (there's no place to show it: canEnd has it)
	}
	last := len(exprs) - 1
	rest, isMultiple := c.multiple(exprs[last])
	for i, e := range exprs {
		if i >= len(want.list) && want.rest == nil {
			if i == last && isMultiple { // (`return f()`, which can be nothing)
				return
			}
			n := "nothing"
			if len(want.list) == 1 {
				n = "1 value"
			} else if len(want.list) > 1 {
				n = fmt.Sprintf("%d values", len(want.list))
			}
			c.report(c.info.Spans[e][0], c.info.Spans[exprs[last]][1], RuleReturn, "this returns %d, but the function returns %s", len(exprs), n)
			return
		}
		if v, ok := want.at(i).(*Var); ok {
			// (what T is depends on the call, so only nil is certainly wrong)
			if _, isNil := e.(*ast.NilExpr); isNil && c.info.Casts[e] == nil {
				c.at(e, RuleType, "%s should be %s, not nil (or return %s?)", what(i), v, v)
			} else if c.canBeNil(e) {
				c.atNil(e, func() { c.at(e, RuleNil, "%s should be %s, but this can be nil", what(i), v) }, false)
			}
			continue
		}
		c.value(e, want.at(i), what(i))
	}
	if !isMultiple {
		if missing := missingReturn(want, len(exprs)); missing != nil {
			c.at(exprs[last], RuleReturn, "this returns %d, but the function also returns %s", len(exprs), missing)
		}
		return
	}
	for i := len(exprs); i < len(want.list); i++ {
		if got := rest.at(i - last); !canBe(got, want.at(i), 0) {
			c.at(exprs[last], RuleType, "%s should be %s, not %s", what(i), want.at(i), got)
			return
		}
	}
}

// missingReturn returns the type of the first value from n on that can't be left out.
func missingReturn(want returns, n int) Type {
	for _, t := range want.list[min(n, len(want.list)):] {
		if t == Type(Never) {
			return nil
		}
		if _, isVar := t.(*Var); isVar || !acceptsNil(t) {
			return t
		}
	}
	return nil
}

// canEnd reports whether a function can get to its end, or to a `return` without a
// value.
func (c *checker) canEnd(fn *ast.FunctionExpr) bool {
	if slices.ContainsFunc(c.info.Funcs[fn].Returns, func(exprs []ast.Expr) bool { return len(exprs) == 0 }) {
		return true
	}
	end, ok := c.flowOf().ends[fn]
	return ok && !end.isMaybe && !slices.ContainsFunc(end.ifs, func(r reach) bool { return !c.isReached(r) })
}

func (c *checker) isReached(r reach) bool {
	if r.known == nil {
		call, ok := r.e.(*ast.FuncCallExpr)
		return !ok || c.callReturns(call).at(0) != Type(Never)
	}
	n := narrowing{File: c.File, done: map[*fact]Type{}, isNow: true}
	return n.withFact(r.known, c.expr(r.e)) != Type(Never)
}
