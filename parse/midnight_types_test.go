package parse

import (
	"reflect"
	"strings"
	"testing"

	"github.com/taybart/midnight/ast"
)

func parseTypes(t *testing.T, src string) ([]ast.Stmt, []TypeSpan) {
	t.Helper()
	types := &Types{}
	chunk, err := ParseMidnightWithOptions(strings.NewReader(src), "<test>", MidnightOptions{Types: types})
	if err != nil {
		t.Errorf("%s\n%v", src, err)
		return nil, nil
	}
	return chunk, types.Spans
}

// Each type is parsed, printed, and parsed again.
func TestMidnightTypeExprs(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"string", ""},
		{"nil", ""},
		{"http.Request", ""},
		{"'a' | \"b\"", `"a" | "b"`},
		{"-1 | 2 | true", ""},
		{"string?", ""},
		{"string[]", ""},
		{"string?[]?", ""},
		{"A | B?", ""},
		{"(A | B)?", ""},
		{"(A | B)[]", ""},
		{"((A))", "A"},
		{"\n  | A\n  | B", "A | B"},
		{"{}", ""},
		{"{ a: number, b: { c: T? }, }", "{ a: number, b: { c: T? } }"},
		{"{ [string]: number[], n: number }", ""},
		{"{ type: string; as: string }", "{ type: string, as: string }"},
		{"() -> ()", ""},
		{"(a: string, b: number?) -> string", ""},
		{"(string, ...: any) -> (T?, string)", ""},
		{"() -> (string, ...: any)", ""},
		{"(a: A) -> (b: B) -> C", "(a: A) -> (b: B) -> C"},
		{"(A) -> B | C", ""}, // returns B | C
		{"((A) -> B) | C", ""},
		{"((A) -> B)?", ""},
		{"((A) -> B)[]", ""},
		{"Map<string, T>", ""},
		{"Map<string, List<T>>", ""},
		{"A<B<C<D>>>", ""},
		{"A<(x: T) -> U>[]", ""},
	} {
		want := tt.want
		if want == "" {
			want = tt.src
		}
		for _, src := range []string{tt.src, want} {
			_, spans := parseTypes(t, "local x: "+src+" = 1")
			if len(spans) == 1 && spans[0].Type.String() == want {
				continue
			}
			t.Errorf("%s: got %v, want %s", src, spans, want)
		}
	}
}

// Types are marked with «», so each case is also the source without them: both
// have to parse to the same program, and the spans have to be the marked ones.
func TestMidnightTypesErased(t *testing.T) {
	for _, tt := range []struct{ name, src string }{
		{"local", "local x«: number» = 1\nlocal y«: string?»\nlocal a«: A», b«: B» = f()"},
		{"const", "const x«: number[]» = { 1 }"},
		{"module and global", "module x«: number» = 1\nmodule y«: T»\nglobal z«: number» = 2"},
		{"destructure", "local { a, b: c = 1 }«: T» = t\nlocal [d]«: T[]» = t"},
		{"no space", "local x«:Map<string, T>»= y\nlocal z«:A<B<T>>»= y"},
		{"parameters", "local function f(a«: A», b«: B?» = 1, { c }«: C», ...«: D») { g(a, b, c, ...) }"},
		{"named varargs", "function f(...rest«: string») { g(rest) }"},
		{"returns", "function f()«: T» { return 1 }\nfunction t.f()«: (T, U)» { return 1, 2 }\nfunction t:g()«: { a: T }» { return self }"},
		{"returns a function", "function f()«: (a: T) -> U» { return g }"},
		{"type parameters", "function f«<T>»(x«: T»)«: T» { return x }\nlocal function g«<T, U>»() {}\nfunction t:h«<T>»() {}"},
		{"arrow", "local f = (a«: A»)«: B» -> a\nlocal g = ()«: (A, B)» -> (1, 2)\nlocal h = (a)«: A?» => { return self }"},
		{"arrow returning a function", "local f = (a)«: ((b: B) -> C)» -> (b) -> a"},
		{"arrow as an argument", "f((a)«: { x: T }» -> a, (b)«: T | U» -> b)"},
		{"arrow in a return", "local function f() { return (a«: T»)«: T» -> a }"},
		{"for", "for i, v«: T» in ipairs(t) { f(i, v) }\nfor { a }«: T», b in t { f(a, b) }"},
		{"type", "«type A = { a: number }»\nf()\n«type B<T> = A | T»;g()\nif x { «type C = nil» }"},
		{"type on many lines", "f()\n«type A =\n  | 'a' -- one\n  | 'b'»\ng()"},
		{"as", "local x = f()« as T»\nlocal y = a + b« as T», 2\nf(x« as T», (y« as U»).z)\n(x« as T»).y = 1"},
		{"as and operators", "local x = a == b« as T» && c« as number» > 3 || !d« as T»"},
		{"as in a string", `f("{x« as string»} {(x« as number»):%d}")`},
		{"as in a header", "if x« as boolean» { f() }\nfor v in t« as T» { f(v) }"},
		{"as after catch", "local x = f()« as T» catch 0\nlocal y = f() catch e { return e« as T» }"},
		{"markup", "local C = (p«: Props»)«: Element» -> <a href={p.x« as { y: T }»}>{p.y« as T»}</a>"},
		{"class", "local class A {\n  legs«: number» = 4\n  static«: T» = 1\n  new(n«: string») { self.name = n }\n  get«<T>»(k«: T»)«: T?» { return self[k] }\n  static of()«: A» { return A.new('x') }\n}"},
		{"if and match", "local x«: T» = if a« as T» { b« as T» } else { c }\nlocal y = match x { 1 => { (a)«: T» -> a } _ => { 2 } }"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			typed := strings.NewReplacer("«", "", "»", "").Replace(tt.src)
			var want, erased []string
			for i, part := range strings.Split(tt.src, "«") {
				if i > 0 {
					span, rest, _ := strings.Cut(part, "»")
					want = append(want, span)
					erased = append(erased, strings.Repeat("\n", strings.Count(span, "\n")))
					part = rest
				}
				erased = append(erased, part)
			}

			got, spans := parseTypes(t, typed)
			plain, none := parseTypes(t, strings.Join(erased, ""))
			if !reflect.DeepEqual(got, plain) { // (including the lines)
				t.Errorf("the types changed the program\n--- with\n%s\n--- without\n%s", Dump(got), Dump(plain))
			}
			if len(none) > 0 {
				t.Errorf("types in the erased source: %v", none)
			}
			var texts []string
			for _, s := range spans {
				texts = append(texts, typed[s.Start:s.End])
			}
			for i := range want {
				want[i] = strings.TrimSpace(want[i])
			}
			if strings.Join(texts, "\n;") != strings.Join(want, "\n;") {
				t.Errorf("got spans %q\nwant %q", texts, want)
			}
		})
	}
}

// A class field with only a type is dropped.
func TestMidnightDeclaredField(t *testing.T) {
	got, spans := parseTypes(t, "local class A { name: string; b: T\n c: 'x' | nil, f() {} }")
	want, _ := parseTypes(t, "local class A { \n f() {} }")
	if !reflect.DeepEqual(got, want) || len(spans) != 3 {
		t.Errorf("got %d types and\n%s\nwant\n%s", len(spans), Dump(got), Dump(want))
	}
}

// Code that looks like a type, but isn't: it kept its meaning.
func TestMidnightNotTypes(t *testing.T) {
	for _, src := range []string{
		"local type = 1\ntype = 2\nprint(type(x), type)\ntype(x)\ntype.a = 1",
		"local as = 1\nas = 2\nlocal y = as\nas(y)",
		"local x = y\nas = 1",
		"local t = { type = 1, as = 2 }\nprint(t.type, t.as)",
		"local type\nlocal as, z = as, 1",
		"(obj):method()\nlocal x = (obj):method(1).y",
		"local x = (a):b() < c\nlocal y = a < b",
		"match (x) { (a):b() => { f() } }",
		"local f = (type, as) -> type",
		"local { type: t, as } = x",
		"for type, as in pairs(t) { f(type, as) }",
		"f(\"{(a):b()}\")",
	} {
		if _, spans := parseTypes(t, src); len(spans) > 0 {
			t.Errorf("%s\ngot types: %v", src, spans)
		}
	}
}

func TestMidnightTypeErrors(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"local x: = 1", "expected a type"},
		{"local x: function = 1", "a function type is ex."},
		{"local x: { T } = 1", "a list is written `T[]`"},
		{"local x: { a, b: T } = 1", "field 'a' needs a type"},
		{"local x: (A, B) = 1", "unexpected type list '(A, B)'"},
		{"local x: ()? = 1", "unexpected type list '()'"},
		{"local x: (a: A) = 1", "expected '->'"},
		{"local x: (...: A, B) -> C = 1", "'...' must be last"},
		{"local x: string<T> = 1", "doesn't take parameters"},
		{"local x: \"{a}\" = 1", "can't have interpolation"},
		{"local x: List<T = 1", "expected '>'"},
		{"type string = 1", "it's builtin"},
		{"type A<nil> = 1", "it's builtin"},
		{"const x: T", "needs a value"},
		{"local x:", "expected a type"},
		{"local class A { static x: T }", "fields are already static"},
	} {
		_, err := ParseMidnight(strings.NewReader(tt.src), "<test>")
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s\ngot error %v, want %s", tt.src, err, tt.want)
		}
	}
}
