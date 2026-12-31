package types

import (
	"strings"
	"testing"

	"github.com/taybart/midnight/parse"
)

const todosModule = `--- Something to do.
type Todo = { id: number, title: string, done: boolean? }
type Mode = 'all' | 'open'
module class Store {
  items: Todo[]
  --- Adds a todo.
  add(todo: Todo): Todo { return todo }
}
--- Finds a todo.
module function find(id: number): Todo? {}
module const limit = 10
`

func testWorld(t *testing.T, files map[string]string) *World {
	return &World{Resolve: func(module, _ string) *Source {
		text, ok := files[module]
		if !ok {
			return nil
		}
		src, _, err := Parse(module, text, parse.MidnightOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return src
	}}
}

// declared returns the type of the last declaration of name.
func declared(t *testing.T, f *File, name string) string {
	for i := len(f.Symbols.Decls) - 1; i >= 0; i-- {
		if f.Symbols.Decls[i].Name == name {
			return f.Decl(i).String()
		}
	}
	t.Fatalf("%s isn't declared", name)
	return ""
}

// The type of `x` in each source.
func TestInfer(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"number", `local x = 1 + 2`, "number"},
		{"interpolation", `local x = "a{1}"`, "string"},
		{"one interpolation", `local x = "{1}"`, "string"},
		{"global class as a type", "class A { f(): A { return g() } }\nlocal x = A.new():f()", "A"},
		{"annotation", `local x: number? = f()`, "number?"},
		{"cast", `local x = f() as string[]`, "string[]"},
		{"table", `local x = { a = 1, b = { c = 'd' } }`, "{ a: number, b: { c: string } }"},
		{"list", `local x = { 1, 2 }`, "number[]"},
		{"same shapes", `local x = { { a = 1 }, { a = 2 } }`, "{ a: number }[]"},
		{"const table", `const t = { a = { b = 1 } }
local x = t.a.b`, "number"},
		{"assigned field", `local t = {}
t.a = 'b'
local x = t.a`, "string"},
		{"field that starts as nil", `local t = { a = nil }
t.a = 1
local x = t.a`, "number?"},
		{"variable that starts as nil", `local x
x = 'a'`, "string?"},
		{"added items", `local x = {}
x[#x + 1] = 'a'`, "string[]"},
		{"table.insert", `local x = {}
table.insert(x, 1)`, "number[]"},
		{"map", `local x = {}
x[f() as string] = true`, "{ [string]: boolean }"},
		{"or default", `local a: string? = nil
local x = a || 'b'`, "string"},
		{"and", `local a: boolean = f()
local x = a && 1`, "false | number"},
		{"if expression", `local x = if f() { 1 } else { 'a' }`, "number | string"},
		{"match expression", `local x = match f() { 1 => { 'a' } _ => { nil } }`, "string?"},
		{"catch", `local g = (): number -> 1
local x = g() catch nil`, "number?"},
		{"return", `local function g() { return 'a', 1 }
local _, x = g()`, "number"},
		{"return in a branch", `local function g(a) { if a { return 1 } }
local x = g()`, "number?"},
		{"recursive function", `local function x(n: number) { if n == 0 { return 1 }
return x(n - 1) }`, "(n: number) -> number"},
		{"arrow", `local x = (a: number, ...: string) -> a`, "(a: number, ...: string) -> number"},
		{"parameter default", `local function g(x = 'a') {}`, "string"},
		{"varargs", `local function g(...x: number) {}`, "number[]"},
		{"destructure", `type P = { a: { b: number } }
local { a: x }: P = f()`, "{ b: number }"},
		{"list destructure", `local [_, x] = { 1, 'a' }`, "string"},
		{"ipairs", `local t: string[] = {}
for _, x in ipairs(t) {}`, "string"},
		{"pairs", `local t: { [string]: boolean } = {}
for x in pairs(t) {}`, "string"},
		{"pairs of fields", `for _, x in pairs({ a = 1 }) {}`, "number"},
		{"next", `for _, x in next, { 'a' } {}`, "string"},
		{"gmatch", `for x in ('a b'):gmatch('%w') {}`, "string"},
		{"count", `for x = 1, 2 {}`, "number"},
		{"string method", `local x = ('a'):upper():len()`, "number"},
		{"method on a string field", `local t = { a = 'b' }
local x = t.a:sub(1)`, "string"},
		{"generic", `function first<T>(list: T[]): T? { return list[1] }
local x = first({ 'a' })`, "string?"},
		{"generic with a function", `const { map } = require('midnight.markup')
local x = map({ 1 }, (n) -> "{n}")`, "string[]"},
		{"parameter of a callback", `const { map } = require('midnight.markup')
map({ 'a' }, (x) -> x)`, "string"},
		{"parameter of an annotated function", `type F = (a: string) -> number
local f: F = (x) -> 1`, "string"},
		{"parameter in a table", `type T = { f: (a: string) -> number }
local f: T = { f = (x) -> 1 }`, "string"},
		{"generic type", `type R<T> = { value: T }
local r: R<number> = f()
local x = r.value`, "number"},
		{"recursive type", `type Node = { next: Node?, value: number }
local n: Node = f()
local x = n.next.next.value`, "number"},
		{"type that's itself", `type A = A
local a: A = f()
local x = a.b`, "any"},
		{"pcall", `local ok, x = pcall((): number -> 1)`, "number"},
		{"markup", `local x = <p>hi</p>`, "Element"},
		{"instance", `local class A { n = 1 }
local x = A.new()`, "A"},
		{"instance field", `local class A { new() { self.n = 1 } }
local x = A.new().n`, "number"},
		{"method", `local class A { f(): string { return '' } }
local x = A.new():f()`, "string"},
		{"inherited method", `local class A { f() { return 1 } }
local class B : A {}
local x = B.new():f()`, "number"},
		{"super", `local class A { f() { return 1 } }
local class B : A { f() { local x = super.f(self) } }`, "number"},
		{"class as a type", `local class A { n: number }
local a: A = f()
local x = a.n`, "number"},
		{"metatable class", `local M = {}
M.__index = M
function M.new() { return setmetatable({ n = 1 }, M) }
function M:get() { return self.n }
local x = M.new():get()`, "any"},
		{"function on a table", `local M = {}
function M.f(): number {}
local x = M.f()`, "number"},
		{"module table", `module function f(): number {}
local x = f()`, "number"},
		{"require", `const todos = require('todos')
local x = todos.find(1)`, "Todo?"},
		{"required field", `const { find } = require('todos')
local x = find(1).title`, "string"},
		{"type from a module", `const todos = require('todos')
local t: todos.Todo = f()
local x = t.id`, "number"},
		{"class from a module", `const { Store } = require('todos')
local x = Store.new().items`, "Todo[]"},
		{"missing module", `local x = require('nope').a.b()`, "any"},
		{"module with a slash", "const { cx } = require('midnight/markup')\nlocal x = cx('a')", "string"},
		{"class names", `const { css } = require('midnight.markup')
const s = css({ card = { color = 'red' }, ['@keyframes a'] = {} })
local x = s.card`, "string"},
		{"unknown", `local x = nope.a(1)`, "any"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, _, err := Parse("main", tt.src, parse.MidnightOptions{})
			if err != nil {
				t.Fatal(err)
			}
			f := testWorld(t, map[string]string{"todos": todosModule}).File(src)
			if got := declared(t, f, "x"); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestModulesThatRequireEachOther(t *testing.T) {
	files := map[string]string{
		"a": "const b = require('b')\nmodule function f(): number {}\nmodule const g = b.g",
		"b": "const a = require('a')\nmodule const g = a.f()",
	}
	w := testWorld(t, files)
	f := w.File(w.Resolve("a", ""))
	if got := declared(t, f, "g"); got != "number" {
		t.Errorf("got %s", got)
	}
}

// complete returns the names offered at the `|` in src.
func complete(t *testing.T, src string) []string {
	t.Helper()
	offset := strings.IndexByte(src, '|')
	text := src[:offset] + src[offset+1:]
	f := testWorld(t, map[string]string{"todos": todosModule}).File(ParseAt("main", text, offset, parse.MidnightOptions{}))
	names := []string{}
	for _, item := range f.Complete() {
		names = append(names, item.Name)
	}
	return names
}

const animal = `local class Animal {
  name: string
  legs = 4
  new(name: string) { self.name = name
    self.age = 1 }
  speak() {}
  static of() {}
}
`

func TestComplete(t *testing.T) {
	const todo = "type Todo = { id: number, title: string }\nlocal t: Todo = f()\n"
	tests := []struct{ name, src, want string }{
		{"field", todo + "print(t.|)", "id title"},
		{"part of a field", todo + "print(t.ti|)", "id title"},
		{"before a name", todo + "print(t.|ti)", "id title"},
		{"a statement", todo + "t.|", "id title"},
		{"before another statement", todo + "t.|\nlocal y = 1", "id title"},
		{"condition without a block", todo + "if t.|", "id title"},
		{"condition with a block", todo + "if t.| { print(1) }", "id title"},
		{"unclosed call", todo + "print(t.|", "id title"},
		{"interpolation", todo + `print("a {t.|}")`, "id title"},
		{"markup", todo + "local p = <p id={t.|}>hi</p>", "id title"},
		{"in a function that isn't closed", todo + "function g() {\n  t.|\n", "id title"},
		{"in a module function", "module function g(t: { a: number }) {\n  t.|\n}\nmodule const z = 1", "a"},
		{"instance", animal + "local a = Animal.new('x')\nprint(a.|)", "name legs age speak"},
		{"methods", animal + "local a = Animal.new('x')\na:|", "speak"},
		{"class", animal + "print(Animal.|)", "legs new speak of"},
		{"self", "local class A {\n  n: number\n  f() { self.| }\n  g() {}\n}", "n f g"},
		{"self methods", "local class A {\n  n: number\n  f() { self:| }\n  g() {}\n}", "f g"},
		{"super", "local class A { f() {} }\nlocal class B : A {\n  f() { super.| }\n}", "f new"},
		{"optional", "local t: { a: number }? = nil\nprint(t.|)", "a"},
		{"module", "const todos = require('todos')\ntodos.|", "limit Store find"},
		{"destructured require", "const { | } = require('todos')", "limit Store find"},
		{"some already destructured", "const { find, | } = require('todos')", "limit Store"},
		{"class names", "const { css } = require('midnight.markup')\nconst s = css({ card = {}, ['@media x'] = {}, title = {} })\nlocal x = <p class={s.|}/>", "card title"},
		{"type", "type Mine = number\nlocal x: M|", "Mine string number boolean any nil unknown never File thread"},
		{"type in a module", "const todos = require('todos')\nlocal x: todos.| = nil", "Todo Mode Store"},
		{"comment", todo + "-- t.|", ""},
		{"string", todo + "print('t.|')", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(complete(t, tt.src), " "); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

// Sources where a union's `|` would be taken for the cursor: here it's `^`.
func TestCompleteLiterals(t *testing.T) {
	const mode = "type Mode = 'all' | 'open'\nlocal function f(m: Mode, t: { mode: Mode }?) {}\nlocal m: Mode = 'all'\n"
	tests := []struct{ name, src, want string }{
		{"argument", mode + "f('^')", "all open"},
		{"unclosed condition", mode + "if m == '^", "all open"},
		{"unclosed keys", mode + "local t: { mode: Mode } = { ^", "mode"},
		{"unclosed argument", mode + "f('^", "all open"},
		{"variable", mode + "local x: Mode = '^'", "all open"},
		{"field", mode + "f('all', { mode = '^' })", "all open"},
		{"comparison", mode + "if m == '^' {}", "all open"},
		{"match", mode + "match m { '^' => {} }", "all open"},
		{"return", mode + "function g(): Mode { return '^' }", "all open"},
		{"keys", mode + "f('all', { ^ })", "mode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			offset := strings.IndexByte(tt.src, '^')
			text := tt.src[:offset] + tt.src[offset+1:]
			f := testWorld(t, nil).File(ParseAt("main", text, offset, parse.MidnightOptions{}))
			names := []string{}
			for _, item := range f.Complete() {
				names = append(names, item.Name)
			}
			got := strings.Join(names, " ")
			if strings.HasSuffix(tt.name, "keys") {
				got, _, _ = strings.Cut(got, " ") // (then the names in scope)
			}
			if got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestCompleteNames(t *testing.T) {
	names := " " + strings.Join(complete(t, `local a = 1
local function f(b) {
  for c in pairs({}) { print(|) }
  local late = 1
}
local later = 1
module const exported = 1`), " ") + " "
	if !strings.HasPrefix(names, " c b f a exported ") {
		t.Errorf("got %s", names)
	}
	if !strings.Contains(names, " print ") {
		t.Errorf("no builtins: %s", names)
	}
	for _, name := range []string{" late ", " later ", parse.CursorMarker} {
		if strings.Contains(names, name) {
			t.Errorf("%s is offered: %s", name, names)
		}
	}
}

func TestHover(t *testing.T) {
	const src = `const todos = require('todos')
local class Dog { name: string -- what it's called
}
--- Counts.
local function count(list: todos.Todo[], from = 1): number { return #list }
local t = todos.find(1)
print(t.title, count({}), Dog.new().name, todos.find(2), ("a"):upper())
local s: { mode: string } = { mode = 'a' }
`
	tests := []struct{ at, code, doc string }{
		{"count({", "local function count(list: Todo[], from: number?): number", "Counts."},
		{"t = todos", "local t: Todo?\n\ntype Todo = {\n  id: number,\n  title: string,\n  done: boolean?,\n}", ""},
		{"title", "(field) title: string", "Something to do."},
		{"name,", "(field) name: string", "what it's called"},
		{"find(2", "function find(id: number): Todo?", "Finds a todo."},
		{"upper", "function upper(s: string): string", ""},
		{"print(", "global function print(...: any)", ""},
		{"Todo[]", "type Todo = {\n  id: number,\n  title: string,\n  done: boolean?,\n}", "Something to do."},
		{"mode = ", "(field) mode: string", ""},
	}
	parsed, _, err := Parse("main", src, parse.MidnightOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f := testWorld(t, map[string]string{"todos": todosModule}).File(parsed)
	for _, tt := range tests {
		t.Run(tt.at, func(t *testing.T) {
			h := f.Hover(strings.Index(src, tt.at))
			if h == nil {
				t.Fatal("nothing")
			}
			if h.Code != tt.code || h.Doc != tt.doc {
				t.Errorf("got  %q %q\nwant %q %q", h.Code, h.Doc, tt.code, tt.doc)
			}
		})
	}
}

func TestDefinition(t *testing.T) {
	const src = `const todos = require('todos')
type Point = { px: number }
local p: Point = { px = 1 }
print(p.px, todos.find(1).title, ('a'):len())
local q: todos.Todo = nil
`
	tests := []struct{ at, path, word string }{
		{"px,", "main", "px: number"},
		{"px = 1", "main", "px: number"},
		{"title", "todos", "title"},
		{"find", "todos", "find(id"},
		{"Point =", "main", "Point"},
		{"Point = {", "main", "Point"},
		{"todos.Todo", "todos", "Todo ="},
		{"len", "", ""},
	}
	parsed, _, err := Parse("main", src, parse.MidnightOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f := testWorld(t, map[string]string{"todos": todosModule}).File(parsed)
	for _, tt := range tests {
		loc := f.Definition(strings.LastIndex(src, tt.at))
		if tt.path == "" {
			if loc != nil {
				t.Errorf("%s: got %+v", tt.at, loc)
			}
			continue
		}
		if loc == nil {
			t.Errorf("%s: nothing", tt.at)
			continue
		}
		if want := strings.Index(loc.File.Text, tt.word); loc.File.Path != tt.path || loc.Start != want {
			t.Errorf("%s: got %s %d, want %s %d", tt.at, loc.File.Path, loc.Start, tt.path, want)
		}
	}
}
