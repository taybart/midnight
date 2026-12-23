package lua

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

const markupLuaOnlyEnv = "MIDNIGHT_TEST_MARKUP_LUA_ONLY"

func init() { markupLuaOnly = os.Getenv(markupLuaOnlyEnv) != "" }

// Runs the markup tests again w/ only the lua version of the runtime.
func TestMarkupLuaOnly(t *testing.T) {
	if markupLuaOnly {
		t.Skip("already is")
	}
	cmd := exec.Command(os.Args[0], "-test.run", "Markup|JSON", "-test.v")
	cmd.Env = append(os.Environ(), markupLuaOnlyEnv+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if n := strings.Count(string(out), "\n--- PASS"); n < 20 {
		t.Errorf("only %d tests ran", n)
	}
}

// Makes random pages, and returns everything they render to: as they are,
// mounted, and after each of their actions.
const markupRandomPages = `
local { h, raw, json, map, state, render, document, mount, dispatch } = require('midnight.markup')

local seed = 1
local function rnd(n) { seed = (seed * 16807) % 2147483647; return seed % n + 1 }
local function pick(list) { return list[rnd(#list)] }

local TEXT = { 'plain', '<b>&"\'', '', 'a b', 'ünï', '\n x ' }
local TAGS = { 'div', 'p', 'ul', 'my-el', 'br', 'img', 'style', 'script', 'title' }
local KEYS = { 'id', 'title', 'class', 'style', 'key', 'data-x', 'onclick', 'on:input', 'onChange', 'hidden', 'children', 'define:vars' }
local text = setmetatable({}, { __tostring = () -> '<tostring>' })

local function value(depth) {
  local n = rnd(depth > 2 && 7 || 10)
  if n == 1 { return true } elseif n == 2 { return false } elseif n == 3 { return rnd(300) / 4 }
  elseif n <= 6 { return pick(TEXT) } elseif n == 7 { return nil }
  local out = {}
  for i = 1, rnd(3) { out[i] = value(depth + 1) }
  for _ = 1, rnd(3) { out[pick({ 'b', 'a', 'color', 'on' })] = value(depth + 1) }
  return out
}

local tree
local function Counter(props) {
  local s = state({ n = 0 })
  return <button class={{ 'btn', on = s.n > 0 }} onclick={() -> { s.n += 1 }}>{s.n}{props.children}</button>
}
local function Wrap(props) { return props.children }
local function Nested(props) { return <Wrap><section>{props.children}</section></Wrap> }

function tree(depth) {
  local n = rnd(depth > 4 && 7 || 20)
  if n <= 2 { return pick(TEXT) } elseif n == 3 { return rnd(1000) / 8 } elseif n == 4 { return rnd(2) == 1 }
  elseif n == 5 { return raw('<i>raw</i>') } elseif n == 6 { return rnd(4) == 1 && text || nil } elseif n == 7 { return json({ a = '</x>' }) }
  local children, count = {}, rnd(5) - 1
  for i = 1, count { children[i] = tree(depth + 1) }
  if n == 8 { return h(nil, nil, unpack(children, 1, count)) }
  if n == 9 { local child = tree(depth + 1); return () -> child }
  local props = {}
  for _ = 1, rnd(4) - 1 {
    local key = pick(KEYS)
    -- (rarely: most of these are errors)
    if key != 'define:vars' || rnd(12) == 1 {
      props[key] = if key:sub(1, 2) == 'on' && rnd(4) > 1 { () -> nil } else { value(0) }
    }
    if rnd(60) == 1 { props[key] = text }
  }
  if n <= 13 {
    props.children = nil
    return h(pick({ Counter, Wrap, Nested }), props, unpack(children, 1, count))
  }
  local tag = pick(TAGS)
  if (tag == 'br' || tag == 'img') && rnd(10) > 1 { count = 0 }
  return h(tag, props, unpack(children, 1, count))
}

return (n) -> {
  seed = n * 7919
  local page = h('main', nil, tree(0), tree(0), tree(0))
  local out = {}
  local function add(ok, html) { out[#out + 1] = tostring(ok) .. ' ' .. tostring(html) }
  add(pcall(render, page))
  mount(() -> page, { morph = false })
  local ok, html = pcall(document, page)
  add(ok, html)
  if ok {
    local ids = {}
    for id in html:gmatch('midnight%.rpc%(&#39;(.-)&#39;') { ids[#ids + 1] = id }
    for id in html:gmatch("midnight%.rpc%('(.-)'") { ids[#ids + 1] = id }
    for _, id in ipairs(ids) { add(pcall(() -> dispatch(id, {}).body)) }
    add(#ids > 0, 'actions')
  }
  return table.concat(out, '\n---\n')
}
`

// Addresses of tables (ex. in a style), which are never the same.
var address = regexp.MustCompile(`0x[0-9a-f]+`)

func TestMarkupRenderersMatch(t *testing.T) {
	if markupLuaOnly {
		t.Skip("compares both")
	}
	load := func(luaOnly bool) (*LState, LValue) {
		markupLuaOnly = luaOnly
		defer func() { markupLuaOnly = false }()
		L := NewState()
		if err := L.DoMidnightString(markupRandomPages); err != nil {
			t.Fatal(err)
		}
		return L, L.Get(-1)
	}
	render := func(L *LState, fn LValue, n int) string {
		if err := L.CallByParam(P{Fn: fn, NRet: 1, Protect: true}, LNumber(n)); err != nil {
			t.Fatal(err)
		}
		defer L.Pop(1)
		return address.ReplaceAllString(L.Get(-1).String(), "0x")
	}
	goL, goFn := load(false)
	defer goL.Close()
	luaL, luaFn := load(true)
	defer luaL.Close()

	rendered, failed, actions := 0, 0, 0
	for n := 1; n <= 500; n++ {
		got, want := render(goL, goFn, n), render(luaL, luaFn, n)
		if got != want {
			t.Fatalf("page %d:\n go: %s\nlua: %s", n, got, want)
		}
		if strings.HasPrefix(want, "true") {
			rendered++
		} else {
			failed++
		}
		if strings.HasSuffix(want, "true actions") {
			actions++
		}
	}
	t.Logf("%d rendered, %d errors, %d w/ actions", rendered, failed, actions)
	if rendered < 300 || failed < 30 || actions < 200 {
		t.Error("the pages don't cover enough")
	}
}

// A component can catch the error of a render in it.
func TestMarkupCaughtRender(t *testing.T) {
	L := NewState()
	defer L.Close()
	err := L.DoMidnightString(`
local { state, render, mount, document, dispatch } = require('midnight.markup')
local Bad = () -> error('bad')
local App = () -> {
  local s = state({ n = 0 })
  local ok = pcall(render, <p>lost<Bad/></p>)
  return <main><button onclick={() -> { s.n += 1 }}>{s.n}</button>{() -> { pcall(render, <p>lost<Bad/></p>) return 'x' }}{tostring(ok)}</main>
}
local html = document(mount(() -> <App/>, { morph = false }))
local id = html:match("midnight%.rpc%('(.-)'")
return html:match('<main.-</main>') .. '\n' .. dispatch(id, {}).body`)
	if err != nil {
		t.Fatal(err)
	}
	got := L.Get(-1).String()
	for _, want := range []string{`>0</button>xfalse</main>`, `<template data-midnight-target=`, `>1</button>xfalse</main></template>`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "lost") {
		t.Errorf("has html of a render that failed:\n%s", got)
	}
}

// h's errors say where the element is, w/ or w/o Go.
func TestMarkupHErrors(t *testing.T) {
	for source, want := range map[string]string{
		"local h = require('midnight.markup').h\nlocal x = <Missing/>\nreturn x":                            ":2: markup: component is nil",
		"local h = require('midnight.markup').h\nlocal x = h(1, nil)\nreturn x":                             ":2: markup: invalid element type (number)",
		"local h = require('midnight.markup').h\nlocal x = h({}, nil)\nreturn x":                            ":2: markup: invalid element type (table)",
		"local h = require('midnight.markup').h\nlocal x = h(setmetatable({}, { __index = {} }))\nreturn x": ":2: markup: invalid element type (table)",
	} {
		L := NewState()
		err := L.DoMidnightString(source)
		L.Close()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngot %v, want %s", source, err, want)
		}
	}
}
