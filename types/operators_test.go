package types

import (
	"fmt"
	"strings"
	"testing"

	"github.com/taybart/midnight/parse"
)

const operatorPrelude = `type T = { id: number, name: string, kind: 'a' | 'b' }
class Plain { x = 1 }
class Vec { x = 1
  __add(o: any): number { return 1 }
}
local t: T = { id = 1, name = 'a', kind = 'a' }
local s = tostring(1)
local n, b, f = 1, true, () -> 1
local plain, vec = Plain.new(), Vec.new()
local function maybe(): number? { return nil }
`

// The problems in each source, after the prelude: `rule text`, or none.
func TestReturnAndOperatorProblems(t *testing.T) {
	const conv, ret = "conversion ", "return : "
	tests := []struct{ name, src, want string }{
		// returns
		{"wrong type", "local f = (): number -> 'a'", "type 'a'"},
		{"right", "function g(x: boolean): number { if x { return 1 } else { return 2 } }", ""},
		{"nil", "function g(): number { return maybe() }", "nil maybe()"},
		{"can end", "function g(x: boolean): number { if x { return 1 } }", ret + "number"},
		{"never returns a value", "function g(): number { print(1) }", ret + "number"},
		{"empty return", "function g(x: boolean): number { if x { return }\nreturn 1 }", ret + "number"},
		{"optional", "function g(x: boolean): number? { if x { return 1 } }", ""},
		{"empty body", "function g(): number {}", ""},
		{"error", "function g(): number { error('x') }", ""},
		{"never", "function die(): never { error('x') }\nfunction g(): number { die() }", ""},
		{"endless loop", "function g(): number { while true { } }", ""},
		{"repeat", "function g(): number { repeat { return 1 } until true }", ""},
		{"loop", "function g(): number { while n > 0 { return 1 } }", ret + "number"},
		{"every type", "function g(x: number | string): number { if type(x) == 'number' { return x } elseif type(x) == 'string' { return 1 } }", ""},
		{"every case", "function g(): number { match t.kind { 'a' => { return 1 } 'b' => { return 2 } } }", ""},
		{"every boolean", "function g(b: boolean): number { match b { true => { return 1 } false => { return 0 } } }", ""},
		{"a missing case", "function g(k: 'a' | 'b'): number { match k { 'a' => { return 1 } } }", ret + "number; match k"},
		{"too few", "local f = (): (number, string) -> 1", "return 1"},
		{"too many", "local f = (): number -> (1, 2)", "return 2"},
		{"optional second", "local f = (): (number, string?) -> 1", ""},
		{"second", "local f = (): (number, string) -> (1, 2)", "type 2"},
		{"from a call", "function g(): (string, string) { return s:gsub('a', 'b') }", "type s:gsub('a', 'b')"},
		{"extra from a call", "function g(): string { return s:gsub('a', 'b') }", ""},
		{"varargs", "function g(...: number): (...: number) { return ... }", ""},
		{"generic", "function g<A>(x: A): A { return x }", ""},
		{"if expression", "function g(): number { return if b { 1 } else { 'b' } }", "type 'b'"},
		{"comment", "---@return number\nfunction g() { return 'a' }", "type 'a'"},
		{"set somewhere else", "local o = { x = nil }\nfunction g(): string { if o.x { return o.x }\nreturn 'a' }", ""},

		// operators
		{"wrong", "print(t + 1, f * 2, -b, {} .. 'a', #n)", "type t; type f; type b; type {}; type n"},
		{"a word", "print('x' * 2)", "type 'x'"},
		{"boolean in a string", "print('a' .. b)", "type b"},
		{"number in a string", "print('a' .. n, \"{b}\")", ""},
		{"metamethod", "print(vec + 1, 1 + vec)", ""},
		{"no metamethod", "print(plain + 1)", "type plain"},
		{"a table made here", "local q = {}\nprint(q + 1, q .. 'a')", ""},
		{"any", "local g = (x) -> x + 1 < x", ""},
		{"one of a union", "local g = (x: number | string) -> print(x + 1, x < 3)", ""},
		{"order", "print(s < n, s < 'a', n <= 2)", "type s < n"},
		{"order of tables", "print(t < t)", "type t"},
		{"nil operand", "local g = (x: number?) -> { print(x + 1, x + 2) }", "nil x"},
		{"nil from a call", "print(maybe() + 1)", "nil maybe()"},
		{"nil checked", "local g = (x: number?) -> { if x { print(x + 1) } }", ""},
		{"nil assignment", "local g = (x: number?) -> { x += 1 }", "nil x"},
		{"tonumber", "local x = tonumber(s)\nprint(x + 1, tonumber(s) * 2)", ""},
		{"tonumber of an if", "local x = tonumber(if b { s } else { '1' })\nprint(x >= 1)", ""},
		{"strings", "print(s + 1, '10' * 2, -s, s | 1)", conv + "s; " + conv + "'10'; " + conv + "s; " + conv + "s"},
		{"captures", "local x = s:match('%d')\nprint(x + 1)", conv + "x"},
		{"assignment", "t.id += t.name", conv + "t.name"},
		{"cast", "print(1 + ('2' as any))", ""},

		// ==
		{"never equal", "print(n == s, n == 'a', 'c' != t.kind)", "type s; type 'a'; type 'c'"},
		{"equal", "print(n == 1, s == 'a', t.kind == 'a', t == nil, n == true)", ""},
		{"match", "match n { 1 | 'a' => { } }", "type 'a'"},
	}
	for _, test := range tests {
		src, _, err := Parse("test.mn", operatorPrelude+test.src, parse.MidnightOptions{})
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		w := testWorld(t, map[string]string{"m": ""})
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
