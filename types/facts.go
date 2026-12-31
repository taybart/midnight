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
	factAssigned                 // it's values[index]
	factEither                   // prev or other
)

// fact is what's known about a path. nil is nothing.
type fact struct {
	kind        factKind
	prev, other *fact
	name        string
	values      []ast.Expr
	index       int
}

// flow is what a file's walk found.
type flow struct {
	// What's known at each use of a path. Ones that weren't reached aren't here.
	facts map[ast.Expr]*fact
	uses  []use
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
	for p := range s.facts {
		if strings.Contains(p, path) {
			delete(s.facts, p)
		}
	}
}

func merge(a, b *flowState) *flowState {
	switch {
	case a.isDead:
		return b
	case b.isDead:
		return a
	}
	out := &flowState{facts: map[string]*fact{}, isUnknown: a.isUnknown || b.isUnknown}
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
