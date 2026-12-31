package types

import (
	"strings"
	"testing"

	"github.com/taybart/midnight/parse"
)

func TestCommentTypes(t *testing.T) {
	tests := []struct{ src, want, rest string }{
		{"string the name", "string", "the name"},
		{"string? -- maybe", "string?", "maybe"},
		{"integer[]", "number[]", ""},
		{"string|nil - word", "string | nil", "word"},
		{`'"a"'|'"b"'`, `"a" | "b"`, ""},
		{"table<string, integer[]> all", "{ [string]: number[] }", "all"},
		{"{ a: string, b?: fun(): x, ['c d']: number }", "{ a: string, b: (() -> x)?, c d: number }", ""},
		{"fun(a: string, b?: integer, ...: any): boolean?, string? why", "(a: string, b: number?, ...: any) -> (boolean?, string?)", "why"},
		{"fun(cb: fun(): boolean, n: integer)", "(cb: () -> boolean, n: number) -> ()", ""},
		{"fun(): ok: boolean, err: string", "() -> (boolean, string)", ""},
		{"(string|integer)[]", "(string | number)[]", ""},
		{"vim.api.keyset.x|Map<K, V[]>.", "vim.api.keyset.x | Map<K, V[]>", "."},
		{"[integer, string]", "(number | string)[]", ""},
		{"-1|0x10", "-1 | 0x10", ""},
		{"{ a: string", "{ a: string }", ""}, // (not done)
		{"fun(", "() -> ()", ""},
		{"table<", "{ [any]: any }", ""},
	}
	for _, test := range tests {
		p := &commentType{s: test.src}
		typ := p.typ(false)
		if typ == nil {
			t.Errorf("%s: no type", test.src)
		} else if got := typ.String(); got != test.want || p.rest() != test.rest {
			t.Errorf("%s: got %s, then %q", test.src, got, p.rest())
		}
	}
}

// Comments in Midnight files. The type of `x` in each.
func TestAnnotations(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"param", "---@param a string\nlocal f = (a) -> {\n  local x = a\n}", "string"},
		{"optional param", "---@param a? integer\nfunction f(a) {\n  local x = a\n}", "number?"},
		{"default", "---@param a? integer\nfunction f(a = g()) {\n  local x = a\n}", "number"},
		{"midnight's type wins", "---@param a string\nfunction f(a: number) {\n  local x = a\n}", "number"},
		{"return", "--- Text.\n---@return string? name the name\nfunction f() { return g() }\nlocal x = f()", "string?"},
		{"returns", "---@return boolean ok, string? err\nfunction f() { return g() }\nlocal _, x = f()", "string?"},
		{"return with text", "---@return string the name, or something\nfunction f() { return g() }\nlocal _, x = f()", "nil"},
		{"method", "class A {\n  ---@param n integer\n  ---@return A\n  f(n) { return g(n) }\n}\nlocal x = A.new():f(1)", "A"},
		{"type above", "---@type table<string, integer>\nlocal x = {}", "{ [string]: number }"},
		{"type after", "local x = {} ---@type string[]", "string[]"},
		{"type of a field", "local t = {\n  a = nil, ---@type string?\n}\nlocal x = t.a", "string?"},
		{"class", "---@class P\n---@field private name string\n---@field [integer] boolean\n\n---@param p P\nfunction f(p) {\n  local x = { p.name, p[1] }\n}", "(string | boolean)[]"},
		{"class on a table", "---@class M\n---@field n? integer\nlocal M = { a = '' }\nfunction M:f() { return self.n }\nlocal x = M:f()", "number?"},
		{"parent", "---@class A\n---@field a string\n---@class B: A\n---@type B\nlocal b = g()\nlocal x = b.a", "string"},
		{"alias", "---@alias Mode 'a'|'b'\n---@type Mode[]\nlocal m = g()\nlocal x = m[1]", "Mode"},
		{"alias on lines", "---@alias Mode\n---| 'a' # first\n---| 'b'\n---@type { m: Mode }\nlocal t = g()\nlocal x = t.m", "Mode"},
		{"generic", "---@generic T\n---@param list T[]\n---@return T?\nfunction first(list) { return g() }\nlocal x = first({ 1 })", "number?"},
		{"cast", "function f(a) {\n  ---@cast a string\n  local x = a\n}", "string"},
		{"overload", "---@class C\n---@overload fun(n: integer): string\nlocal C = {}\nlocal x = C(1)", "string"},
		{"not in a string", "local x = \"---@type string\"", "string"},
	}
	for _, test := range tests {
		src, _, err := Parse("test.mn", test.src, parse.MidnightOptions{})
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		if got := declared(t, (&World{}).File(src), "x"); got != test.want {
			t.Errorf("%s: got %s, want %s", test.name, got, test.want)
		}
	}
}

func TestLua(t *testing.T) {
	const module = `local M = {}
M.__index = M

--- Makes one.
---@param name string its name
function M.new(name)
  local self = setmetatable({ name = name }, M)
  self.count = 0
  return self
end

function M:label() return self.name .. '!' end

local function twice(n) return n * 2 end
M.twice = twice
for i, v in ipairs({ 'a' }) do M.last = v end
return M
`
	src, err := ParseLua("m.lua", module)
	if err != nil {
		t.Fatal(err)
	}
	world := func() *World {
		return &World{Resolve: func(name, _ string) *Source { return map[string]*Source{"m": src}[name] }}
	}
	for expr, want := range map[string]string{
		"m.twice(1)":            "number",
		"m.new('a').count":      "number",
		"m.new('a').name":       "string",
		"m.new('a'):label()":    "string",
		"m.last":                "string",
		"require('m').twice(2)": "number",
	} {
		main, _, err := Parse("main.mn", "local m = require('m')\nlocal x = "+expr, parse.MidnightOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := declared(t, world().File(main), "x"); got != want {
			t.Errorf("%s: got %s, want %s", expr, got, want)
		}
	}

	main, _, _ := Parse("main.mn", "local m = require('m')\nm.new('a')", parse.MidnightOptions{})
	f := world().File(main)
	offset := strings.Index(main.Text, "new")
	if h := f.Hover(offset); h == nil || h.Doc != "Makes one.\n\n- `name`: its name" {
		t.Errorf("hover: got %+v", h)
	}
	if loc := f.Definition(offset); loc == nil || loc.File.Text[loc.Start:loc.End] != "new" || !strings.HasPrefix(loc.File.Text[loc.End:], "(name)") {
		t.Errorf("definition: got %+v", loc)
	}

	if src, err := ParseLua("bad.lua", "---@class Bad\n---@field a string\nlocal = 1"); err == nil || len(src.CommentTypes) != 1 {
		t.Errorf("a syntax error: got %v, %+v", err, src.CommentTypes)
	}
}

func TestLibrary(t *testing.T) {
	lib := NewLibrary([]LibraryFile{
		// (the function is found before what it's added to)
		{Path: "a.lua", Text: "---@meta\n---@param id string\n---@return User?\nfunction app.users.get(id) end\n\n---@class Opts\n---@field deep boolean\n"},
		{Path: "b.lua", Text: `---@meta
error('Cannot require a meta file')
--- A person.
---@class User
---@field name string -- what to call them
---@class app
---@field on fun(name: string, fn: fun(user: User, opts: Opts))
app = {}
app.users = {}
local hidden = 1
hidden = 2
`},
		{Path: "util.lua", Module: "app.util", Text: "local M = {}\n---@return User\nfunction M.me() end\nreturn M"},
		{Path: "c.d.mn", Text: "type Point = { x: number, y: number }\nglobal origin: Point = {}\n"},
	})
	if got := strings.Join(lib.Globals(), " "); got != "app origin" {
		t.Errorf("globals: got %s", got)
	}

	file := func(text string) *File {
		src, _, err := Parse("main.mn", text, parse.MidnightOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return (&World{Library: lib}).File(src)
	}
	for src, want := range map[string]string{
		"local x = app.users.get('a')":                                "User?",
		"local x = app.users.get('a').name":                           "string",
		"local x = require('app.util').me().name":                     "string",
		"local x = origin.x":                                          "number",
		"local p: Point = g()\nlocal x = p.y":                         "number",
		"app.on('a', (user, opts) -> {\n  local x = opts.deep\n})":    "boolean",
		"---@param u User\nlocal f = (u) -> {\n  local x = u.name\n}": "string",
		// what a file adds isn't in the others
		"app.extra = 1\nlocal x = app.extra": "any",
	} {
		if got := declared(t, file(src), "x"); got != want {
			t.Errorf("%s: got %s, want %s", src, got, want)
		}
	}

	f := file("local u = app.users.get('a')\nprint(u.name)")
	offset := strings.Index(f.Text, "name")
	if h := f.Hover(offset); h == nil || h.Doc != "what to call them" {
		t.Errorf("hover on a field: got %+v", h)
	}
	if loc := f.Definition(offset); loc == nil || loc.File.Path != "b.lua" || loc.File.Text[loc.Start:loc.End] != "name" {
		t.Errorf("definition of a field: got %+v", loc)
	}
	if loc := f.Definition(strings.Index(f.Text, "app")); loc == nil || loc.File.Path != "b.lua" {
		t.Errorf("definition of a global: got %+v", loc)
	}

	checked := file("app.users.find('a')\napp.users.extra = 1\nlocal u = app.users.get('a')\nif u { print(u.nme) }")
	checked = (&World{Library: lib, Check: true}).File(checked.Source)
	if got := checked.Problems(); len(got) != 2 || got[0].Message != "no field 'find' in 'app.users'" || got[1].Rule != RuleField {
		t.Errorf("problems: got %+v", got)
	}

	names := func(text string) string {
		offset := strings.LastIndex(text, "|")
		src := ParseAt("main.mn", text[:offset]+text[offset+1:], offset, parse.MidnightOptions{})
		var names []string
		for _, item := range (&World{Library: lib}).File(src).Complete() {
			names = append(names, item.Name)
		}
		return " " + strings.Join(names, " ") + " "
	}
	if got := names("app.|"); got != " users on " {
		t.Errorf("fields: got %s", got)
	}
	// (a table in a call that isn't closed yet)
	const opts = "---@param o Opts\nlocal f = (o) -> o\n"
	if got := names(opts + "f({ |"); !strings.HasPrefix(got, " deep ") {
		t.Errorf("keys: got %s", got)
	}
	if got := names("---@param o { as: 'a'|'b' }\nlocal f = (o) -> o\nf({ as = '|"); got != " a b " {
		t.Errorf("a string in a table: got %s", got)
	}
	if got := names("---@param u |\nlocal f = (u) -> u"); !strings.Contains(got, " User ") || !strings.Contains(got, " Point ") {
		t.Errorf("types in a comment: got %s", got)
	}
}
