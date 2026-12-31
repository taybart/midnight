package types

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/taybart/midnight/parse"
)

const markupPrelude = `type R = { ok: true, value: number } | { ok: false, error: string }
type Shape = { kind: 'circle', r: number } | { kind: 'rect', w: number }
type K = 'a' | 'b' | 'c'
local r: R = nil as any
local s: Shape = nil as any
local k: K = 'a' as any
local x: string | number = 1 as any
local rest: any = {}
type Props = { label: string, kind: 'primary' | 'plain', on: ((n: number) -> ())?, big: boolean? }
local Button = ({ label, kind = 'plain', on, big }: Props) -> <button onclick={on} class={kind}>{label}{big}</button>
local Star = ({ name, bright: b }) -> <li class={b}>{name}</li>
local Box = (props: { children: any }) -> <div>{props.children}</div>
local Whole = (props) -> <div>{props.x}</div>
local ui = { Star = Star }
`

func TestMatchAndMarkupProblems(t *testing.T) {
	const field, missing = "unknown-field ", "missing-field "
	tests := []struct{ name, src, want string }{
		{"tagged union", "match r.ok { true => { print(r.value, r.error) } false => { print(r.error, r.value) } }", field + "error; " + field + "value"},
		{"tagged union, if", "if s.kind == 'rect' { print(s.w, s.r) } else { print(s.r, s.w) }", field + "r; " + field + "w"},
		{"by a field that's there", "if !r.error { print(r.value, r.error) }", field + "error"},
		{"left early", "local f = () -> {\nif !r.ok { return }\nprint(r.value, r.error) }", field + "error"},
		{"assigned after", "if s.kind == 'rect' {\ns = rest\nprint(s.r) }", ""},
		{"its field assigned after", "if s.kind == 'rect' {\ns.kind = 'circle'\nprint(s.r) }", ""},
		{"not checked", "print(r.error, s.w)", ""},
		{"type()", "match type(x) { 'string' => { print(x + 1) } 'number' => { print(x + 1) } }", "conversion x"},
		{"every type returns", "function f(): number { match type(x) { 'string' => { return 1 } 'number' => { return 2 } } }", ""},

		{"missing case", "match k { 'a' | 'b' => {} }", "match k"},
		{"guarded case", "match k { 'a' => {} 'b' => {} 'c' if x == 1 => {} }", "match k"},
		{"missing kind", "match s.kind { 'rect' => {} }", "match s.kind"},
		{"missing type", "match type(x) { 'string' => {} }", "match type(x)"},
		{"every case", "match k { 'a' | 'b' => {} 'c' => {} }", ""},
		{"fallback", "match k { 'a' => {} _ => {} }", ""},
		{"known already", "if k != 'c' { match k { 'a' => {} 'b' => {} } }", ""},
		{"any string", "match tostring(1) { 'a' => {} }", ""},
		{"boolean", "match r.ok { true => {} }", ""},
		{"nil isn't missing", "local o: ('a' | 'b')? = nil as any\nmatch o { 'a' => {} 'b' => {} }", ""},

		{"props", "print(<Button label='a' kind='primary' on={(n) -> n + 1} big/>)", ""},
		{"default", "print(<Button label='a'/>)", ""},
		{"missing prop", "print(<Button/>)", missing + "Button"},
		{"unknown prop", "print(<Button label='a' colour='red'/>)", field + "colour"},
		{"misspelled prop", "print(<Button lable='a'/>)", field + "lable"},
		{"wrong prop", "print(<Button label={1} kind='primry' big='x'/>)", "type 1; type 'primry'; type 'x'"},
		{"a prop without a value", "print(<Button label/>)", "type label"},
		{"spread", "print(<Button {...rest}/>, <Button {...rest} label={1}/>)", "type 1"},
		{"key and data-", "print(<Button label='a' key={1} data-x='1'/>)", ""},
		{"without types", "print(<Star nmae='a' bright/>, <ui.Star nam='a'/>)", field + "nmae; " + field + "nam"},
		{"the whole table", "print(<Whole y={1}>a</Whole>)", ""},
		{"children", "print(<Box>a</Box>, <Star>a</Star>)", field + "Star"},
		{"html", "print(<div clas='a' x={1}/>)", ""},
		{"a table with a default", "local f = ({ a, b = 1 }: { a: number, b: number }) -> a + b\nf({ a = 1 })\nf({ b = 1 })", missing + "{ b = 1 }"},
	}
	for _, test := range tests {
		src, _, err := Parse("test.mn", markupPrelude+test.src, parse.MidnightOptions{})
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

// What can be written at `|`, and what it is.
func TestMarkupCompletion(t *testing.T) {
	for _, test := range []struct{ src, want string }{
		{"print(<Button |/>)", "label= kind= on= big"},
		{"print(<Button label='a' |)", "kind= on= big"},
		{"local a = () -> {\n  return <div>\n    <Button la|\n  </div>\n}", "label= kind= on= big"},
		{"print(<Star |/>)", "name= bright="},
		{"print(<ui.Star na|>a</ui.Star>)", "name= bright="},
		{"print(<Button {...rest} |/>)", "label= kind= on= big"},
		{"print(<Button kind='|'/>)", "primary plain"},
		{"print(<Button kind=\"|", "primary plain"},
		{"print(<ui.|/>)", "Star"},
		{"print(<div |/>)", ""},
	} {
		text := markupPrelude + test.src
		at := strings.LastIndex(text, "|")
		src := ParseAt("test.mn", text[:at]+text[at+1:], at, parse.MidnightOptions{})
		var got []string
		for _, item := range testWorld(t, map[string]string{"m": ""}).File(src).Complete() {
			if item.Insert != "" {
				got = append(got, item.Insert)
			} else {
				got = append(got, item.Name)
			}
		}
		if s := strings.Join(got, " "); s != test.want {
			t.Errorf("%s: got %q, want %q", test.src, s, test.want)
		}
	}

	// tags are names
	text := markupPrelude + "print(<But/>)"
	src := ParseAt("test.mn", text, strings.LastIndex(text, "/>"), parse.MidnightOptions{})
	items := testWorld(t, map[string]string{"m": ""}).File(src).Complete()
	if !slices.ContainsFunc(items, func(item Item) bool { return item.Name == "Button" }) {
		t.Errorf("no Button in %+v", items)
	}

	src, _, err := Parse("test.mn", markupPrelude+"print(<Button label='a'/>, <Star name='a'/>)", parse.MidnightOptions{})
	if err != nil {
		t.Fatal(err)
	}
	f := testWorld(t, map[string]string{"m": ""}).File(src)
	if h := f.Hover(strings.LastIndex(src.Text, "label")); h == nil || h.Code != "(field) label: string" {
		t.Errorf("hover: got %+v", h)
	}
	if loc := f.Definition(strings.LastIndex(src.Text, "name=")); loc == nil || loc.Start != strings.Index(src.Text, "name, bright") {
		t.Errorf("definition: got %+v", loc)
	}
}
