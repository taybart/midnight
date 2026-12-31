package types

import (
	"maps"
	"strings"

	"github.com/taybart/midnight/ast"
)

// What flow.go keeps track of.

type factKind int

const (
	factQuiet    factKind = iota // it could be checked in a way that isn't understood
	factTruthy                   // the rest are in addition to prev
	factFalsy                    //
	factNotNil                   //
	factNil                      //
	factType                     // type(x) == name
	factNotType                  //
	factValue                    // it's the literal `name`
	factNotValue                 //
	factField                    // what's known about its field `name` is field
	factAssigned                 // it's values[index]
	factEither                   // prev or other
)

// fact is what's known about a path. nil is nothing.
type fact struct {
	kind        factKind
	prev, other *fact
	field       *fact
	name        string
	// For factValue and factNotValue: the literal is a string, and it's about a field,
	// which any call could change.
	isString, isField bool
	values            []ast.Expr
	index             int
}

// flow is what a file's walk found.
type flow struct {
	// What's known at each use of a path. Ones that weren't reached aren't here.
	facts map[ast.Expr]*fact
	uses  []use
	// The functions whose end can be reached.
	ends map[*ast.FunctionExpr]funcEnd
	// What the parser's own variables are.
	aliases map[string]ast.Expr
}

// funcEnd is how the end of a function is reached: if every one of ifs is true, or
// if isMaybe, in some way that isn't followed.
type funcEnd struct {
	ifs     []reach
	isMaybe bool
}

// reach is something that has to be true for a place to be reached: e with known can
// still be something (an `if` or `match` doesn't have all of its values), or the call e
// returns.
type reach struct {
	e     ast.Expr
	known *fact
}

// use is a value that has to be there: `object.x`, `object:f()`, or `object()`.
type use struct {
	object, expr ast.Expr
}

// flowState is what's known at a place in the file.
type flowState struct {
	facts map[string]*fact // by path
	// It can't be reached, or it isn't known from where.
	isDead, isUnknown bool
	// What else has to be true for it to be reached, see funcEnd.
	funcEnd
}

// reachedIf adds something that has to be true from here on.
func (s *flowState) reachedIf(r reach) {
	s.ifs = append(s.ifs[:len(s.ifs):len(s.ifs)], r)
}

func (s *flowState) clone() *flowState {
	c := *s
	c.facts = maps.Clone(s.facts)
	return &c
}

func (s *flowState) add(path string, kind factKind) {
	if prev := s.get(path); prev == nil || prev.kind != kind {
		s.facts[path] = &fact{kind: kind, prev: prev}
	}
}

func (s *flowState) get(path string) *fact {
	if f := s.facts[path]; f != nil || !s.isUnknown {
		return f
	}
	return &fact{}
}

// forget drops what's known about a path that's changed, and what's in it. (Each
// name in a path ends with `;`, so one is never part of another.)
func (s *flowState) forget(path string) {
	for p, f := range s.facts {
		if strings.Contains(p, path) {
			delete(s.facts, p)
		} else if strings.HasPrefix(path, p) && f.hasField() {
			s.facts[p] = &fact{}
		}
	}
}

func (f *fact) hasField() bool {
	return f != nil && (f.kind == factField || f.prev.hasField() || f.other.hasField())
}

func merge(a, b *flowState) *flowState {
	switch {
	case a.isDead:
		return b
	case b.isDead:
		return a
	}
	out := &flowState{facts: map[string]*fact{}, isUnknown: a.isUnknown || b.isUnknown}
	n := 0
	for n < len(a.ifs) && n < len(b.ifs) && a.ifs[n] == b.ifs[n] {
		n++
	}
	out.ifs = a.ifs[:n]
	out.isMaybe = a.isMaybe || b.isMaybe || len(a.ifs) > n || len(b.ifs) > n
	for path, fa := range a.facts {
		if f := eitherFact(fa, b.get(path)); f != nil {
			out.facts[path] = f
		}
	}
	for path, fb := range b.facts {
		if a.facts[path] == nil && fb.kind == factQuiet {
			out.facts[path] = fb
		}
	}
	return out
}

func eitherFact(a, b *fact) *fact {
	switch {
	case a == b:
		return a
	case a != nil && a.kind == factQuiet:
		return a
	case b != nil && b.kind == factQuiet:
		return b
	case a == nil || b == nil:
		return nil
	}
	return &fact{kind: factEither, prev: a, other: b}
}

// missedBy adds that a condition can be false, to s, which is after it was: the values
// that are left for something in it.
func (w *flowWalker) missedBy(condition ast.Expr, s *flowState) {
	walkExpr(condition, func(e ast.Expr) bool {
		if path := w.path(e); path != "" {
			if known := s.get(path); known != nil {
				s.reachedIf(reach{e, known})
			}
		} else if name, ok := e.(*ast.IdentExpr); ok && w.aliases[name.Value] != nil {
			if x := typeArg(w.aliases[name.Value]); x != nil && w.path(x) != "" { // (`match type(x) {`)
				if known := s.get(w.path(x)); known != nil {
					s.reachedIf(reach{x, known})
				}
			} else { // (`match f() {`)
				s.isMaybe = true
			}
		}
		_, isFunc := e.(*ast.FunctionExpr)
		return !isFunc
	})
}
