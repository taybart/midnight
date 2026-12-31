// Package types works out what the names and expressions in Midnight files are,
// for tools (completion and hover in the language server). It never reports
// anything: what it can't tell is `any`.
//
// Types come from annotations, and otherwise from values. They're worked out
// when asked for (see File.expr), so a file that's required, or a table that
// refers to itself, costs nothing until it's looked at.
package types

import (
	"fmt"
	"strings"

	"github.com/taybart/midnight/parse"
)

// Type is what's known about a value. String returns it as Midnight source,
// more or less: long tables are shortened.
type Type interface {
	String() string
}

// Basic is a builtin type.
type Basic struct{ Name string }

var (
	Any     = &Basic{"any"}
	Unknown = &Basic{"unknown"}
	Never   = &Basic{"never"}
	Nil     = &Basic{"nil"}
	Boolean = &Basic{"boolean"}
	Number  = &Basic{"number"}
	String  = &Basic{"string"}

	// The type of something that's still being worked out, ex. what a recursive
	// function returns. Unions leave it out.
	pending = &Basic{"any"}

	True  = &Literal{Value: "true"}
	False = &Literal{Value: "false"}
)

// Literal is the type of one string, number, or boolean.
type Literal struct {
	Value    string
	IsString bool
}

func (l *Literal) base() Type {
	switch {
	case l.IsString:
		return String
	case l.Value == "true" || l.Value == "false":
		return Boolean
	}
	return Number
}

type Union struct{ Types []Type }

// Var is a type parameter, ex. T in `function first<T>(list: T[]): T?`.
type Var struct{ Name string }

// Named is a declared type. It's only looked into when needed (see expand),
// since it can refer to itself.
type Named struct {
	Name string
	Args []Type
	file *File
	span *parse.TypeSpan
}

// Func is a function.
type Func struct {
	TypeParams []string
	Params     []Param
	Vararg     Type // or nil
	// The function has a `self` that isn't in Params (ex. a class's method).
	HasSelf bool
	// It can be called in other ways too.
	HasOverloads bool
	rets         func() returns
}

type Param struct {
	Name       string
	Type       Type
	HasDefault bool
	// Not annotated: Type is a guess, from a default or how it's used.
	IsInferred bool
	// For `{ a, b = 1 }`: the names in it that have a default, and when it isn't
	// annotated, a table with all of them.
	defaults map[string]bool
	names    *Table
}

// returns is what a function returns: list, then any number of rest (when it
// isn't nil).
type returns struct {
	list []Type
	rest Type
}

func (t *Func) returns() returns {
	if t.rets == nil {
		return returns{rest: Any}
	}
	return t.rets()
}

func (r returns) at(i int) Type {
	switch {
	case i < len(r.list):
		return r.list[i]
	case r.rest != nil:
		return r.rest
	}
	return Nil
}

// Table is a table: its fields, and the keys and values of its other items.
type Table struct {
	Fields []*Member
	Key    Type // nil when there are only fields
	Value  Type
	// Each `[key]: value`, when there are many (Key and Value are all of them).
	indexes [][2]Type
	// Made by a table constructor (so fields can be added to it), instead of
	// written as a type. Its other items are in items.
	inferred bool
	items    []tableItem
	// What `__index` in its metatable is, or the class it extends, or nil.
	parent func() Type
	// Declared in comments (`---@class`), so it can have type parameters, and
	// fields can be added to it too. calls is what it is when it's called.
	isClass bool
	calls   *Func
	// Whose files can add fields to it.
	world *World
}

// tableItem is `[key] = value`, or an item of a list when key is nil.
type tableItem struct {
	key, value func() Type
}

// Class is a class. ClassTable is the class itself (`Animal` in `Animal.new()`),
// and Instance is what it makes.
type Class struct {
	Name    string
	Members []*Member
	parent  func() Type
	world   *World
	// It can have members that aren't known.
	isOpen bool
}

type (
	ClassTable struct{ Class *Class }
	Instance   struct{ Class *Class }
)

// Member is a field of a table or class.
type Member struct {
	Name string
	// Called with `:` (it has a `self`), or in a class, `static`.
	IsMethod, IsStatic bool
	// Only on instances of the class, not the class itself.
	IsInstance bool
	// Where it's defined. File is nil if that isn't known.
	File       *File
	Start, End int

	value lazy
}

// Type returns the member's type.
func (m *Member) Type() Type { return m.value.get() }

// withAssigned adds the types a variable is assigned to t, when it starts as nil.
func (w *World) withAssigned(t Type, assigned []func() Type) Type {
	if t != Nil && !w.Check || len(assigned) == 0 {
		return t
	}
	types := []Type{t}
	for _, value := range assigned {
		types = append(types, value())
	}
	return union(types...)
}

// lazy is a type that's worked out the first time it's needed.
type lazy struct {
	world *World
	eval  func() Type
	// Values assigned to it later, which count if it starts as nil.
	assigned []func() Type
	// It's declared, so what's assigned to it doesn't change what it is.
	isDeclared bool
	done       Type
	step       int // the World's when it was done
	busy       bool
}

func (l *lazy) get() Type {
	if l.done != nil && (l.step == final || l.step == l.world.step) {
		return l.done
	}
	if l.busy {
		return pending
	}
	l.busy = true
	t := l.eval()
	if !l.isDeclared || t == Type(Nil) {
		t = l.world.withAssigned(t, l.assigned)
	}
	l.busy = false
	l.done, l.step = t, l.world.currentStep()
	return t
}

// The step of something that was worked out when all files were set up.
const final = -1

// currentStep returns when it is: what's worked out while a file is being set up
// is only good until the next field is added to something.
func (w *World) currentStep() int {
	if w.building == 0 {
		return final
	}
	return w.step
}

/* Unions {{{ */

// union returns the type of a value that's any one of types.
func union(types ...Type) Type {
	var flat []Type
	var add func(t Type)
	add = func(t Type) {
		if u, ok := t.(*Union); ok {
			for _, t := range u.Types {
				add(t)
			}
		} else if t != nil && t != Type(pending) && t != Type(Never) {
			flat = append(flat, t)
		}
	}
	for _, t := range types {
		add(t)
	}

	has := map[string]bool{}
	var out []Type
	hasNil := false
	for _, t := range flat {
		if t == Type(Nil) {
			hasNil = true
			continue
		}
		name := t.String()
		if table, ok := t.(*Table); ok && table.isChecked() && strings.Contains(name, "...") {
			name = fmt.Sprintf("%p", table) // (shortened, so it can look like others)
		}
		if !has[name] {
			has[name] = true
			out = append(out, t)
		}
	}
	// (`true | false` is boolean, and `'a' | string` is string)
	if has["true"] && has["false"] && !has["boolean"] {
		has["boolean"] = true
		out = append(out, Boolean)
	}
	kept := out[:0]
	for _, t := range out {
		if l, ok := t.(*Literal); !ok || !has[l.base().String()] {
			kept = append(kept, t)
		}
	}
	if hasNil && !(len(kept) == 1 && kept[0] == Type(Any)) {
		kept = append(kept, Nil)
	}
	switch len(kept) {
	case 0:
		if len(types) > 0 {
			return types[0]
		}
		return Never
	case 1:
		return kept[0]
	}
	return &Union{Types: kept}
}

// filter returns the parts of a type that keep returns something for, with
// what it returns.
func filter(t Type, keep func(Type) Type) Type {
	parts := []Type{}
	for _, part := range partsOf(t) {
		if t := keep(part); t != nil {
			parts = append(parts, t)
		}
	}
	if len(parts) == 0 {
		return Never
	}
	return union(parts...)
}

// partsOf returns the types in a union, looking into named types that are one.
func partsOf(t Type) []Type {
	if n, ok := t.(*Named); ok {
		if u, ok := expand(n).(*Union); ok {
			t = u
		}
	}
	u, ok := t.(*Union)
	if !ok {
		return []Type{t}
	}
	var parts []Type
	for _, t := range u.Types {
		parts = append(parts, partsOf(t)...)
	}
	return parts
}

// truthy returns what t is when it isn't nil or false.
func truthy(t Type) Type {
	return filter(t, func(t Type) Type {
		switch {
		case t == Type(Nil), t.String() == "false":
			return nil
		case t == Type(Boolean):
			return True
		}
		return t
	})
}

// falsy returns what t is when it's nil or false (nothing, for any).
func falsy(t Type) Type {
	return filter(t, func(t Type) Type {
		switch {
		case t == Type(Nil), t.String() == "false":
			return t
		case t == Type(Boolean):
			return False
		}
		return nil
	})
}

func withoutNil(t Type) Type {
	if t == Type(Nil) {
		return t
	}
	return filter(t, func(t Type) Type {
		if t == Type(Nil) {
			return nil
		}
		return t
	})
}

/* }}} */
