package lua

import (
	"fmt"
	"strings"
	"testing"

	"github.com/taybart/midnight/luagen"
	"github.com/taybart/midnight/parse"
)

// Logs what's evaluated, in order: p logs and returns its argument, boom logs
// and throws.
const hoistPrelude = `local out = {}
local p = (v) -> { table.insert(out, tostring(v)); return v }
local boom = (v) -> { p(v); error(v, 0) }
local list = (...) -> { local s = {}; for i = 1, select('#', ...) { s[i] = tostring((select(i, ...))) }; return table.concat(s, ' ') }
local log = () -> table.concat(out, ' ')
`

// if / match / catch expressions inside of other expressions (see
// parse/midnight_hoist.go). Each source (after hoistPrelude) returns a string,
// checked natively and as `midnight compile` output. fns is how many functions
// they add.
var midnightHoistCases = []struct {
	source string
	want   string
	fns    int
}{
	// everything is evaluated in order
	{`local r = list(p(1), if p(true) { p(2) } else { p(3) }, p(4)); return r .. '|' .. log()`, `1 2 4|1 true 2 4`, 0},
	{`local r = p(1) + (if p(true) { p(2) } else { 0 }) * p(3); return r .. '|' .. log()`, `7|1 true 2 3`, 0},
	{`local t = { p(1), k = p(2), [p('i')] = if p(false) { 0 } else { p(3) }, p(4) }; return t[1] .. t.k .. t.i .. t[2] .. '|' .. log()`, `1234|1 2 i false 3 4`, 0},
	{`local t = {}; local f = () -> { p('t'); return t }; f().x = if p(true) { p(1) } else { 0 }; return t.x .. '|' .. log()`, `1|t true 1`, 0},
	{`local a, b = p(1), if p(true) { p(2) } else { 0 }; return a .. b .. '|' .. log()`, `12|1 true 2`, 0},
	{`return list(p(1), p(2) catch 0) .. '|' .. log()`, `1 2|1 2`, 0},
	{`return list(p(1), boom('e') catch p(2), p(3)) .. '|' .. log()`, `1 2 3|1 e 2 3`, 0},
	// a local that's changed by what's hoisted
	{`local x = 1; local bump = () -> { x += 1; return x }; return list(x, if true { bump() } else { 0 }, x)`, `1 2 2`, 0},
	{`local x = 1; local bump = () -> { x += 1; return x }; x += if true { bump() } else { 0 }; return tostring(x)`, `4`, 0},
	// only evaluated when it's needed
	{`local r = p(false) && (if p(1) { 1 } else { 2 }) || p('or'); return r .. '|' .. log()`, `or|false or`, 0},
	{`local r = p(nil) || (if p(true) { p('b') } else { 2 }); return r .. '|' .. log()`, `b|nil true b`, 0},
	{`if p(true) || (if p(1) { true } else { false }) { return log() }; return ''`, `true`, 0},
	{`if p(true) { p('a') } elseif list(if p(1) { 1 } else { 2 }) == '1' { p('b') }; return log()`, `true a`, 0},
	{`if p(false) { p('a') } elseif list(if p(true) { 1 } else { 2 }) == '1' { p('b') }; return log()`, `false true b`, 0},
	{`local v = match 2 { 1 => { 'a' } list(if p(true) { 2 } else { 3 }) => { 'no' } 2 => { 'c' } _ => { 'd' } }; return v .. log()`, `ctrue`, 0},
	{`match 2 { tonumber(if p(true) { 2 } else { 3 }) => { p('hit') } _ => { p('miss') } }; return log()`, `true hit`, 0},
	// loops
	{`local i = 0; while list(if i < 3 { p(i) } else { 'x' }) != 'x' { i += 1; if i == 2 { continue }; p('b') }; return log()`, `0 b 1 2 b`, 0},
	{`for i = 1, p(if p(true) { 2 } else { 3 }) { p('i') }; return log()`, `true 2 i i`, 0},
	{`for _, v in ipairs({ if true { p(1) } else { 0 }, p(2) }) { p(v) }; return log()`, `1 2 1 2`, 0},
	{`local i = 0; repeat { i += 1; local done = i == 2 } until list(if done { 1 } else { 2 }) == '1'; return tostring(i)`, `2`, 1},
	// statements, returns, and values that are more than one value
	{`p(if true { 1 } else { 2 }); return log()`, `1`, 0},
	{`local two = () -> (1, 2); local a, b, c = if true { 0 } else { 9 }, two(); return list(a, b, c)`, `0 1 2`, 0},
	{`local two = () -> (1, 2); return list(two(), if true { 0 } else { 9 }, two())`, `1 0 1 2`, 0},
	{`local f = (...) -> { return list(..., if true { ... } else { 0 }, ...) }; return f('a', 'b')`, `a a a b`, 0},
	{`local f = (n) -> { return (n, "n{if n > 1 { 's' } else { '' }}") }; local n, s = f(2); return n .. s`, `2ns`, 0},
	// other places
	{`local f = (a, b = list(if a { 1 } else { 2 })) -> b; return f(true) .. f(false) .. f(true, 'x')`, `12x`, 0},
	{`local { a = list(if true { 1 } else { 2 }) } = {}; return a`, `1`, 0},
	{`local class A { v = list(if true { 1 } else { 2 }) }; return A.new().v`, `1`, 0},
	{`local t = { 1, 2 }; t[if true { 2 } else { 1 }] += 5; return list(t[1], t[2])`, `1 7`, 0},
	{`const t = { a = if true { 1 } else { 2 } }; return tostring(t.a) .. tostring(table.isfrozen(t))`, `1true`, 0},
	{`return tostring(<ul><li>a</li>{if true { <b>x</b> } else { nil }}<li class={if false { 'y' } else { 'z' }}>c</li></ul>)`, `<ul><li>a</li><b>x</b><li class="z">c</li></ul>`, 0},
	// nested
	{`return list(if true { list(p(1), if p(false) { 2 } else { p(3) }) } else { 4 }, p(5)) .. '|' .. log()`, `1 3 5|1 false 3 5`, 0},
	// ... in a default isn't the enclosing function's
	{`local f = (a, b = (() -> 5)() catch 0) -> b; return tostring(f(1))`, `5`, 1},
}

func TestMidnightHoist(t *testing.T) {
	for _, c := range midnightHoistCases {
		source := hoistPrelude + c.source
		chunk, err := parse.ParseMidnight(strings.NewReader(source), "<string>")
		if err != nil {
			t.Errorf("%s\n%v", c.source, err)
			continue
		}
		generated := luagen.Generate(chunk)
		// functions called right away, or protected
		if fns := strings.Count(generated, "(function(") + strings.Count(generated, "pcall(function("); fns < c.fns || c.fns == 0 && fns != 0 {
			t.Errorf("%s\nmade %d functions, want %d:\n%s", c.source, fns, c.fns, generated)
		}
		for _, run := range []struct {
			name string
			fn   func(L *LState) error
		}{
			{"native", func(L *LState) error { return L.DoMidnightString(source) }},
			{"luagen", func(L *LState) error { return L.DoString(generated) }},
		} {
			L := NewState()
			if err := run.fn(L); err != nil {
				t.Errorf("%s (%s)\n%s\n%v", c.source, run.name, generated, err)
			} else if got := L.Get(-1).String(); got != c.want {
				t.Errorf("%s (%s)\n%s\n  got  %s\n  want %s", c.source, run.name, generated, got, c.want)
			}
			L.Close()
		}
	}
}

// Hoisting doesn't use up a function's locals: what doesn't fit stays in a
// function.
func TestMidnightHoistLimits(t *testing.T) {
	const cond = `if x { 'a' } else { 'b' }`
	repeat := func(n int, f func(i int) string) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString(f(i))
		}
		return b.String()
	}
	for name, source := range map[string]string{
		"values":    "local x = true\nlocal t = {" + repeat(150, func(int) string { return cond + "," }) + "}\nreturn t[150]",
		"locals":    repeat(180, func(i int) string { return fmt.Sprintf("local v%d = 1\n", i) }) + "local x = true\nreturn tostring(" + cond + ")",
		"arguments": "local x = true\nreturn (select(150, " + repeat(150, func(int) string { return "1," }) + cond + "))",
		// (many statements don't add up)
		"statements": "local x = true\nlocal r\n" + repeat(500, func(int) string { return "r = tostring(" + cond + ")\n" }) + "return r",
	} {
		L := NewState()
		if err := L.DoMidnightString(source); err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got, want := L.Get(-1).String(), map[string]string{"arguments": "1"}[name]; got != want && got != "a" {
			t.Errorf("%s: got %s", name, got)
		}
		L.Close()
	}
}

// A catch that exits still only works where it's lowered in the enclosing
// function.
func TestMidnightHoistExitingCatch(t *testing.T) {
	for _, source := range []string{
		`g(if a { f() catch { return } } else { 1 })`,
		`local v = 1 + (f() catch { return })`,
		`return g(f() catch e { return e })`,
	} {
		_, err := parse.ParseMidnight(strings.NewReader(source), "<string>")
		if err == nil || !strings.Contains(err.Error(), "only works as the value of a declaration") {
			t.Errorf("%s: got %v", source, err)
		}
	}
}
