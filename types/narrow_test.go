package types

import (
	"fmt"
	"strings"
	"testing"

	"github.com/taybart/midnight/parse"
)

const nilPrelude = `type Todo = { id: number, title: string, next: Todo?, done: (() -> ())? }
function find(id: number): Todo? {}
function load(id: number): (Todo?, string?) {}
function need(t: Todo) {}
function valid(t: any): boolean {}
local t = find(1)
local m = require('m')
`

// The nil warnings in each source, after the prelude: `line: text`.
func TestNil(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"field", "print(t.id)", "1: t"},
		{"only the first use", "print(t.id)\nprint(t.title)", "1: t"},
		{"argument", "need(t)", "1: t"},
		{"result", "print(find(1).id)", "1: find"},
		{"field of a field", "need(t)\nif t { print(t.next.id) }", "1: t; 2: next"},
		{"call", "if t { t.done() }", "1: done"},
		{"annotated local", "local n: Todo? = nil\nprint(n.id)", "2: n"},
		{"parameter", "local f = (n: Todo?) -> n.id", "1: n"},
		{"optional to a default", "local f = (n: number = 1) -> n\nf(tonumber('1'))", ""},

		{"if", "if t { print(t.id) }", ""},
		{"else", "if !t { print(1) } else { print(t.id) }", ""},
		{"after an if", "if t { print(1) }\nprint(t.id)", "2: t"},
		{"elseif", "if m.x { print(t.id) } elseif t { print(t.id) } else { print(1) }", "1: t"},
		{"early return", "function f() {\nif !t { return }\nprint(t.id)\n}", ""},
		{"error", "if !t { error('no') }\nprint(t.id)", ""},
		{"assert", "assert(t)\nprint(t.id)", ""},
		{"assert returns", "local n = assert(find(1))\nprint(n.id)", ""},
		{"!= nil", "if t != nil { print(t.id) }", ""},
		{"== nil", "if t == nil || t.id == 1 { return }\nprint(t.id)", ""},
		{"and", "print(t && t.id)\nif t && t.id == 1 { need(t) }", ""},
		{"or", "print(!t || t.id)\nif !t || t.id == 1 { need(t) }", "2: t"},
		{"or a value", "need(t || { id = 1, title = 'a' })", ""},
		{"if expression", "local x = if t { t.id } else { 1 }", ""},
		{"match", "match t { nil => { print(1) } _ => { print(t.id) } }", ""},
		{"type()", "if type(t) == 'table' { print(t.id) }\nif type(t) != 'table' { return }\nneed(t)", ""},
		{"field", "if t && t.next { print(t.next.id) }", ""},
		{"field changed", "if t && t.next { t.next = find(2)\nprint(t.next.id) }", "2: next"},
		{"index", "local all: { [string]: Todo? } = {}\nlocal k = 'a'\nif all[k] { print(all[k].id) }", ""},

		{"given a value", "t = { id = 1, title = 'a' }\nprint(t.id)", ""},
		{"given a default", "if !t { t = { id = 1, title = 'a' } }\nprint(t.id)", ""},
		{"||=", "t ||= { id = 1, title = 'a' }\nprint(t.id)", ""},
		{"given something else", "if t { t = find(2)\nprint(t.id) }", "2: t"},
		{"while", "local n = t\nwhile n { print(n.id)\nn = n.next }", ""},
		{"changed in a loop", "if t { for i = 1, 2 { print(t.id)\nt = find(i) } }", "1: t"},
		{"continue", "for i = 1, 2 { local n = find(i)\nif !n { continue }\nprint(n.id) }", ""},
		{"break", "while true { local n = find(1)\nif !n { break }\nprint(n.id) }", ""},

		{"value and error", "function f() {\nlocal n, err = load(1)\nif err { return }\nprint(n.id)\n}", ""},
		{"value and error, unchecked", "local n, err = load(1)\nprint(n.id)", "2: n"},
		{"checked before", "local ok = t != nil\nif ok { print(t.id) }", ""},
		{"checked by a function", "if valid(t) { print(t.id) }", ""},
		{"in a function", "if t { local f = () -> t.id }", ""},
		{"set in a function", "local n: Todo? = nil\nlocal f = () -> { n = find(1) }\nf()\nprint(n.id)", ""},
		{"declared before its value", "local n\nif m.x { n = { id = 1 } }\nprint(n.id)", ""},
		{"catch", "local n = find(1) catch { return }\nif !n { return }\nprint(n.id)", ""},
		{"any", "print(m.x.y)", ""},

		{"match that can't fail", "print(('a'):match('^%s*(.-)%s*$'):upper(), string.match('a', '^%s*'):upper())", ""},
		{"match that can", "print(('a'):match('^%s*$'):upper())\nprint(('a'):match('b'):upper())", "1: match; 2: match"},
	}
	for _, test := range tests {
		src, _, err := Parse("test.mn", nilPrelude+test.src, parse.MidnightOptions{})
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		w := testWorld(t, map[string]string{"m": "module x = nil as any"})
		w.Check = true
		var got []string
		for _, p := range w.File(src).Problems() {
			line := strings.Count(src.Text[len(nilPrelude):p.Start], "\n") + 1
			if p.Rule != RuleNil {
				t.Errorf("%s: %+v", test.name, p)
			}
			got = append(got, fmt.Sprintf("%d: %s", line, src.Text[p.Start:p.End]))
		}
		if s := strings.Join(got, "; "); s != test.want {
			t.Errorf("%s: got %q, want %q", test.name, s, test.want)
		}
	}
}

// What a name is where it's used.
func TestNarrowedHover(t *testing.T) {
	for _, test := range []struct{ src, want string }{
		{"if t { print(|t) }", "t: Todo\n"},
		{"print(|t)", "t: Todo?\n"},
		{"local f = (x: string | number) -> {\nif type(x) == 'string' { print(|x) }\n}", "x: string"},
		{"local f = (x: string | number) -> {\nif type(x) == 'string' { return }\nprint(|x)\n}", "x: number"},
		{"local f = (x: string | number) -> {\nif type(x) == 'string' { x = 1 }\nprint(|x)\n}", "x: string | number"},
	} {
		text := nilPrelude + test.src
		at := strings.Index(text, "|t)")
		if at < 0 {
			at = strings.Index(text, "|x)")
		}
		src, _, err := Parse("test.mn", text[:at]+text[at+1:], parse.MidnightOptions{})
		if err != nil {
			t.Fatal(err)
		}
		h := testWorld(t, map[string]string{"m": ""}).File(src).Hover(at)
		if h == nil || !strings.Contains(h.Code+"\n", test.want) {
			t.Errorf("%s: got %+v, want %q", test.src, h, test.want)
		}
	}
}
