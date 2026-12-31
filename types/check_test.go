package types

import (
	"fmt"
	"strings"
	"testing"

	"github.com/taybart/midnight/parse"
)

const checkPrelude = `type Theme = 'dark' | 'light'
type Todo = { id: number, title: string, note: string? }
local class Animal {
  name: string
  new(name: string) { self.name = name }
  speak(): string { return self.name }
  eat(food: string, amount: number?) { print(food, amount) }
  static of(name: string): Animal { return Animal.new(name) }
}
local class Dog : Animal { bark() {} }
local class Rock {}
local function show(todo: Todo, theme: Theme = 'dark') {}
local function loose(a, b) {}
local todo: Todo = { id = 1, title = 'a' }
local pet = Animal.new('x')
local m = require('m')
`

// The problems in each source, after the prelude: `rule text`, or none.
func TestProblems(t *testing.T) {
	tests := []struct{ name, src, want string }{
		// arguments
		{"too many for a method", "pet:speak('hi')", "arguments 'hi'"},
		{"too many", "show(todo, 'dark', 1, 2)", "arguments 1, 2"},
		{"too many without types", "loose(1, 2, 3)", "arguments 3"},
		{"too few", "show()", "arguments show"},
		{"too few for a method", "pet:eat()", "arguments eat"},
		{"optional", "pet:eat('a')\nshow(todo)\nloose()", ""},
		{"unknown count", "show(table.unpack())\npet:eat(loose())", ""},
		{"varargs", "local f = (...) -> 1\nf(1, 2, 3)\nprint(1, 2)", ""},
		{"dot for a method", "pet.speak()", "arguments speak"},
		{"self given", "pet.speak(pet)", ""},
		{"colon for a static function", "Animal:of('a')", "arguments of"},
		{"string method", "('a'):rep(2)\n('a'):upper(1)", "arguments 1"},
		{"reassigned function", "local f = () -> 1\nf = (a) -> a\nf(1)", ""},
		{"overloads", "---@param a string\n---@overload fun()\nlocal f = (a) -> a\nf()", ""},

		// types
		{"string for a number", "pet:eat('a', 'b')", "type 'b'"},
		{"nil", "show(nil)", "type nil"},
		{"one of the strings", "show(todo, 'drak')", "type 'drak'"},
		{"a string that could be one", "local s = tostring(1)\nshow(todo, s)", ""},
		{"could be nil", "local s = tostring(1) as string?\npet:eat(s)", "nil s"},
		{"could be right", "local x = 1\nif todo { x = 'a' }\npet:eat(x)", ""},
		{"a default isn't a type", "local f = (x = 1) -> pet:eat(x)", ""},
		{"table for a string", "pet:eat({})", "type {}"},
		{"wrong class", "local f = (a: Animal) -> a\nf(Rock.new())", "type Rock.new()"},
		{"a subclass", "local f = (a: Animal) -> a\nf(Dog.new('a'))", ""},
		{"annotated local", "local n: number = 'a'", "type 'a'"},
		{"annotated local, later", "local n: number = 1\nn = 'a'", "type 'a'"},
		{"field", "todo.title = 1", "type 1"},
		{"field to nil", "todo.note = nil", ""},
		{"if expression", "show(todo, if m { 'dark' } else { 'blue' })", "type 'blue'"},
		{"cast", "show('a' as any)", ""},
		{"generic", "local f: (string[]) -> () = (a) -> print(a)\nf({ 'a', 1 })", "type 1"},
		{"function", "local f = (g: () -> number) -> g\nf(1)\nf(() -> 1)", "type 1"},

		// fields
		{"unknown field", "print(todo.titel)", "unknown-field titel"},
		{"unknown method", "pet:speek()", "unknown-field speek"},
		{"inherited", "print(Dog.new('a').name, Dog.new('a'):speak())", ""},
		{"a field given later", "pet.age = 1\nprint(pet.age)", ""},
		{"unknown field set", "todo.titel = 'a'", "unknown-field titel"},
		{"in a table", "show({ id = 1, title = 'a', noet = 'b' })", "unknown-field noet"},
		{"missing", "show({ id = 1 })", "missing-field { id = 1 }"},
		{"filled in later", "local t: Todo = {}", ""},
		{"module", "print(m.limit, m.limitt)", "unknown-field limitt"},
		{"inferred table", "local t = { a = 1 }\nprint(t.b)", ""},
		{"map", "local t: { [string]: number } = {}\nprint(t.b)", ""},
		{"one of a union", "local r = todo as Todo | { error: string }\nprint(r.error, r.eror)", "unknown-field eror"},
		{"any", "local x = m.any()\nprint(x.y.z, x:f(1))", ""},
		{"dynamic class", "local class A { set(k, v) { self[k] = v } }\nprint(A.new().x)", ""},
		{"long lists", "local list = { " + strings.Repeat("{ a = 1, k = 'x', c = 1, d = 1, e = 1, f = 1, g = 1, h = 1, i = 1 }, ", 40) +
			"{ a = 1, k = 'x', c = 1, d = 1, e = 1, f = 1, g = 1, h = 1, i = { deep = 1 } } }\nfor _, x in ipairs(list) { print(x.i.deep) }", ""},
	}
	for _, test := range tests {
		src, _, err := Parse("test.mn", checkPrelude+test.src, parse.MidnightOptions{})
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		w := testWorld(t, map[string]string{"m": "module const limit = 10\nmodule function any(x) { return x }"})
		w.Check = true
		var got []string
		for _, p := range w.File(src).Problems() {
			got = append(got, fmt.Sprintf("%s %s", p.Rule, src.Text[p.Start:p.End]))
		}
		if s := strings.Join(got, "; "); s != test.want {
			t.Errorf("%s: got %q, want %q", test.name, s, test.want)
		}
	}
}

func TestProblemMessages(t *testing.T) {
	src, _, err := Parse("test.mn", checkPrelude+`pet:speak('hi')
show()
pet:eat('a', 1, 2)
show(todo, 'drak')
print(todo.titel)
`, parse.MidnightOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"'speak' takes no arguments, but got 1",
		"'show' is missing an argument: 'todo' (Todo)",
		"'eat' takes at most 2 arguments, but got 3",
		"'theme' should be Theme, not 'drak'",
		"no field 'titel' in Todo (did you mean 'title'?)",
	}
	w := testWorld(t, map[string]string{"m": ""})
	w.Check = true
	problems := w.File(src).Problems()
	if len(problems) != len(want) {
		t.Fatalf("got %+v", problems)
	}
	for i, p := range problems {
		if p.Message != want[i] {
			t.Errorf("got %q, want %q", p.Message, want[i])
		}
	}
}
