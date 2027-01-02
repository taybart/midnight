package types

import (
	"fmt"
	"strings"
	"testing"

	"github.com/taybart/midnight/parse"
)

const genericPrelude = `type Todo = { id: number, title: string, mode: 'all' | 'open' }
type Box<T> = { value: T, set: ((T) -> nil)? }
type Result<T> = { ok: true, value: T } | { ok: false, error: string }
local todos: Todo[] = {}
local unknown: any = 1
local function id<T>(x: T): T { return x }
local function first<T>(list: T[]): T? { return list[1] }
local function map<T, U>(list: T[], f: (T) -> U): U[] { return {} }
local function reduce<T, A>(list: T[], start: A, f: (A, T) -> A): A { return start }
local function pipe<A, B, C>(x: A, f: (A) -> B, g: (B) -> C): C { return g(f(x)) }
local function pair<A, B>(a: A, b: B): (A, B) { return a, b }
local function same<T>(a: T, b: T): T { return a }
local function box<T>(value: T): Box<T> { return { value = value } }
local function ok<T>(value: T): Result<T> { return { ok = true, value = value } }
local function each<T>(o: { items: T[], on: (T) -> nil }) {}
local function set<T>(x: T, p: { v: T }) {}
local function List<T>({ items, render }: { items: T[], render: (T) -> any }) {}
local markup = require('midnight.markup')
`

// What `x` is in each source, after the prelude.
func TestInferGenerics(t *testing.T) {
	for _, test := range []struct{ src, want string }{
		{"local x = first(todos)", "Todo?"},
		{"map(todos, (x) -> x.id)", "Todo"},
		{"local x = map(todos, (t) -> t.id)", "number[]"},
		{"local x = map(map(todos, (t) -> t.id), (n) -> tostring(n))", "string[]"},
		{"local x = reduce(todos, 0, (n, t) -> n + t.id)", "number"},
		{"local x = box('a').value", "string"},
		{"local r = ok(1)\nif r.ok { local x = r.value }", "number"},
		// callbacks know what the ones before them return
		{"pipe(1, (n) -> 'a', (x) -> x)", "string"},
		{"local x = pipe(1, (n) -> todos[n], (t) -> t.title)", "string"},
		// a generic function as an argument
		{"local x = map({ 1 }, id)", "number[]"},
		{"local x = map(todos, box)", "Box<Todo>[]"},
		{"local x = map({ todos }, first)", "(Todo?)[]"},
		// with the type parameters of the function it's in
		{"local function g<T>(a: T) { local x = map({ a }, (b) -> id(b)) }", "T[]"},
		// many values
		{"local _, x = pair(1, 'a')", "string"},
		{"local _, x = pair(pair(1, 'a'))", "string"},
		// it can be either
		{"local x = same(1, 'a')", "number | string"},
		{"local x = same(1, unknown)", "number | any"},
		// functions in a table, and props
		{"each({ items = todos, on = (x) -> print(x) })", "Todo"},
		{"each({ on = (x) -> print(x), items = todos })", "Todo"},
		{"print(<List items={todos} render={(x) -> <li>{x.title}</li>}/>)", "Todo"},
	} {
		src, _, err := Parse("test.mn", genericPrelude+test.src, parse.MidnightOptions{})
		if err != nil {
			t.Errorf("%s: %v", test.src, err)
			continue
		}
		if got := declared(t, testWorld(t, nil).File(src), "x"); got != test.want {
			t.Errorf("%s: got %s, want %s", test.src, got, test.want)
		}
	}
}

func TestGenericProblems(t *testing.T) {
	const name, nilRule = "unknown-type ", "nil "
	for _, test := range []struct{ src, want string }{
		{"map(todos, (t) -> t.titel)", "unknown-field titel"},
		{"each({ items = todos, on = (t) -> print(t.titel) })", "unknown-field titel"},
		{"print(<List items={todos} render={(t) -> t.titel}/>)", "unknown-field titel"},
		{"print(<List items={1} render={(t) -> t.titel}/>)", "type 1"},
		{"pipe(1, (n) -> todos[n], (t) -> t.titel)", "unknown-field titel"},
		{"local x: string[] = map(todos, (t) -> t.id)", "type map(todos, (t) -> t.id)"},
		{"local x: string = same(1, unknown)", ""},
		{"local x: Box<string> = box(1)", "type box(1)"},
		{"local a: Box<(number) -> nil> = unknown\nlocal x: Box<string> = a", "type a"},
		{"local x: Box<string?> = box('a')", ""},
		{"local x: Box<string> = box(unknown)", ""},
		// (the other half of it is right)
		{"local r = ok(1)\nlocal x: Result<string> = r", ""},

		// what T is isn't known in the function, but it isn't nil
		{"function f<T>(x: T): T { return nil }", "type nil"},
		{"function f<T>(x: T): T? { return nil }", ""},
		{"function f<T>(x: T[]): T { return first(x) }", nilRule + "first(x)"},
		{"function f<T>(x: T[]): T { if x[1] { return x[1] } }", "return : T"},
		{"function f<T>(x: T): T { if type(x) != 'table' { return x }\nreturn {} }", ""},

		// names of types
		{"local x: Foo = 1", name + "Foo"},
		{"local x: Tood[] = {}", name + "Tood"},
		{"local x = 1 as { a: Box<Foo> }", name + "Foo"},
		{"function f(x: T): T {}", name + "T; " + name + "T"},
		{"function f<T>(x: T) { local g = (y: T): T -> y }", ""},
		{"function f<T>(x: T) {}\nfunction g(x: T) {}", name + "T"},
		{"type P<A> = { a: A, b: B }", name + "B"},
		{"local class C {\n  a: number = 1\n  map<R>(f: (C) -> R): R? {}\n  b: R?\n}", name + "R"},
		{"--- @generic T\n--- @param x T\nfunction f(x) { local y: T = x }", ""},
		{"--- @param x plugin_db\nfunction f(x) {}", ""},
		{"local x: markup.Elemnt = unknown", name + "markup.Elemnt"},
		{"local x: markup.Element = unknown", ""},
		{"local nope = require('nope')\nlocal { Foo } = require('nope')\nlocal x: nope.A, y: Foo = 1, 2", ""},
		{"local n = (markup):Foo()", "unknown-field Foo"},
		{"local x: Todo<number> = todos[1]", "arguments Todo"},
		{"local x: Box<number, string> = box(1)", "arguments Box"},
		{"local x: Box = box(1)", ""},
	} {
		src, _, err := Parse("test.mn", genericPrelude+test.src, parse.MidnightOptions{})
		if err != nil {
			t.Errorf("%s: %v", test.src, err)
			continue
		}
		w := testWorld(t, nil)
		w.Check = true
		var got []string
		for _, p := range w.File(src).Problems() {
			got = append(got, fmt.Sprintf("%s %s", p.Rule, src.Text[p.Start:p.End]))
		}
		if s := strings.Join(got, "; "); s != test.want {
			t.Errorf("%s: got %q, want %q", test.src, s, test.want)
		}
	}
}

// What can be written at `^`.
func TestCompleteGenerics(t *testing.T) {
	const todo = "id title mode"
	for _, test := range []struct{ src, want string }{
		{"map(todos, (t) -> t.^)", todo},
		{"map(todos, (t) -> t.^", todo},
		{"map(todos, (t) -> {\n  t.^\n})", todo},
		{"map(todos, ({ ^ }) -> 1)", todo},
		{"map(todos, (t) -> t.mode == '^')", "all open"},
		{"pipe(1, (n) -> todos[n], (t) -> t.^", todo},
		{"each({ on = (t) -> t.^, items = todos })", todo},
		{"print(<List items={todos} render={(t) -> t.^", todo},
		{"set(todos[1], { v = { ^ } })", todo},
	} {
		text := genericPrelude + test.src
		at := strings.LastIndex(text, "^")
		f := testWorld(t, nil).File(ParseAt("test.mn", text[:at]+text[at+1:], at, parse.MidnightOptions{}))
		var got []string
		for _, item := range f.Complete() {
			got = append(got, item.Name)
		}
		// (in a table, the names in scope come after)
		if s := strings.Join(got, " "); s != test.want && !(strings.Contains(test.src, "{ ^ } }") && strings.HasPrefix(s, test.want+" ")) {
			t.Errorf("%s: got %q, want %q", test.src, s, test.want)
		}
	}
}
