package lua

import (
	"os"
	"strings"
	"testing"
)

// The official test suite of Lua 5.1 (https://www.lua.org/tests/), in
// _lua5.1-tests. The files are lua.org's, as they are: what isn't run of them, and
// why, is all in this file.

var luaTests = []string{
	"api.lua", "attrib.lua", "big.lua", "calls.lua", "closure.lua", "code.lua",
	"constructs.lua", "db.lua", "errors.lua", "events.lua", "files.lua", "gc.lua",
	"literals.lua", "locals.lua", "math.lua", "nextvar.lua", "pm.lua", "sort.lua",
	"strings.lua", "vararg.lua", "verybig.lua",
}

// suiteChange replaces a part of a file: from the start of `from` to the end of `to`
// (only `from` if it's empty).
type suiteChange struct {
	from, to string
	with     string
	why      string
}

const (
	noDump    = "string.dump isn't supported"
	noLoadlib = "C libraries aren't supported"
	noHooks   = "debug hooks aren't supported"
	noWeak    = "weak tables aren't: Go's collector has no equivalent for them"
	noGC      = "__gc isn't supported"
	message   = "the message is worded differently"
	noLimit   = "there's no such limit"
)

var suiteChanges = map[string][]suiteChange{
	"attrib.lua": {
		{from: "local f, err, when = package.loadlib(", to: "\"luaopen_lib1\")", with: "local f = nil", why: noLoadlib},
		{from: "f, err, when = package.loadlib(\"donotexist\"", to: "\"absent\"))", why: noLoadlib},
	},
	"calls.lua": {
		{from: " and i == 2)", with: ") i = 0", why: "load reads everything before it parses"},
		{from: "x = string.dump(", to: "assert(a() == 1 and _G.x == 1)", why: noDump},
		{from: "x = loadstring(string.dump(", to: "assert(x() == 24)", why: noDump},
	},
	"gc.lua": {
		{from: "assert(dosteps(0) > 10)", to: "assert(dosteps(6) < dosteps(2))", why: "a step is always a full collection"},
		{from: "  repeat\n    local a = {}\n  until gcinfo() > 1000", to: "until gcinfo() < 1000", why: "the count is of the whole Go program"},
		{from: "print('weak tables')", to: "assert(next(a) == string.rep('$', 11))", why: noWeak},
		{from: "collectgarbage(\"stop\")   -- stop collection", to: "assert(not pcall(collectgarbage))", why: noGC},
	},
	"closure.lua": {
		{from: "while x[1] do", with: "while A < 100 do", why: noWeak},
		{from: "assert(C[1] == nil)", why: noWeak},
	},
	"big.lua": {
		{from: "local longs =", to: "\"overflow\"))", why: noLimit + ": it would make a string of 4 GB"},
	},
	"db.lua": {
		{from: "-- testing debug library", to: "assert(debug.gethook() == nil)\n\n\n-- testing access", why: noHooks},
		{from: " to function arguments", to: "-- testing upvalue access", why: noHooks},
		{from: "-- testing count hooks", to: "print\"OK\"", why: noHooks},
	},
	"errors.lua": {
		{from: "  assert(string.find(msg, pt))", why: message},
		{from: "assert(doit\";\")", to: "a=1;;\")", why: "empty statements are allowed, as in Lua 5.2"},
		{from: "assert(doit\"a=math.sin\\n(3)\")", why: "a call can start on the next line, as in Lua 5.2"},
		{from: "checkmessage(\"local a,b,c; (function", to: "\"upvalue 'b'\")", why: message},
		{from: "checkmessage(\"b=1; local aaa='a'", to: "x=-aaa\", \"global 'aaa'\")", why: message},
		{from: "checkmessage([[  -- tail call", to: "\"'sin'\")", why: message},
		{from: "checkmessage([[x = print .. \"a\"]], \"concatenate\")", why: message},
		{from: "checkmessage(\"getmetatable(io.stdin).__gc()\", \"no value\")", why: noGC},
		{from: "assert(lineerror\"\\n\\n for k,v in \\n 3 \\n do \\n print(k) \\n end\" == 4)", why: "it's the line of the for"},
		{from: "local _, stackmsg = xpcall(g, debug.traceback)", to: "assert(i > 15)", why: "there's no room on the stack left for the handler"},
		{from: "assert(not res and type(msg) == 'string')", with: "assert(not res)", why: "an error in the handler is what xpcall returns"},
		{from: "-- testing syntax limits", to: "testrep(\"a=\", \"a^\")", why: noLimit},
		{from: "local a,b = loadstring(s)\nassert(string.find(b, \"line 3\"))", why: noLimit + " for upvalues"},
		{from: "assert(string.find(b, \"line 2\"))", with: "assert(not a)", why: "the syntax error after it is reported first"},
	},
	"verybig.lua": {
		{from: "io.output(file)", with: "io.output(file):setvbuf('full')", why: "files aren't buffered by default, it would take 5 seconds"},
	},
	"nextvar.lua": {
		{from: "for i=0,50 do a[math.pow(2,i)]", with: "for i=0,20 do a[math.pow(2,i)]", why: "a table has an array up to its highest index under 2^26, that's 1 GB here"},
	},
}

// runTestScript runs a loaded script.
func runTestScript(L *LState, fn *LFunction, script string) error {
	if script != "big.lua" {
		L.Push(fn)
		return L.PCall(0, MultRet, nil)
	}
	// this one yields, see all.lua
	L.SetGlobal("big", fn)
	return L.DoString(`local f = coroutine.wrap(big) assert(f() == 'b') assert(f() == 'a')`)
}

// readTestScript reads a script in the current directory, with its changes.
func readTestScript(t *testing.T, script string) string {
	t.Helper()
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	if dir, _ := os.Getwd(); !strings.HasSuffix(dir, "_lua5.1-tests") {
		return source
	}
	for _, c := range suiteChanges[script] {
		start := strings.Index(source, c.from)
		if start < 0 {
			t.Fatalf("%s doesn't have %q", script, c.from)
		}
		end := start + len(c.from)
		if c.to != "" {
			n := strings.Index(source[end:], c.to)
			if n < 0 {
				t.Fatalf("%s doesn't have %q after %q", script, c.to, c.from)
			}
			end += n + len(c.to)
		}
		// (keeps the line numbers)
		lines := strings.Count(source[start:end], "\n") - strings.Count(c.with, "\n")
		source = source[:start] + c.with + strings.Repeat("\n", max(lines, 0)) + source[end:]
	}
	return source
}
