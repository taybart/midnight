package lua

// midnight: runtime library for markup elements (see parse/midnight_markup.go),
// preloaded as `midnight.markup`, the modules it's made of (lib/markup/*.lua),
// and its vendored morph library as `midnight.markup.idiomorph`.

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/taybart/midnight/parse"
)

// MarkupLibName is the module name of the markup runtime (`require('midnight.markup')`).
const MarkupLibName = "midnight.markup"

// MarkupLibOldName is the old (deprecated) name of the markup runtime, the
// same module as MarkupLibName.
const MarkupLibOldName = "midnight.jsx"

// MarkupMorphLibName is the module name of the vendored idiomorph (the script, as
// a string), which midnight.markup inlines in interactive pages.
const MarkupMorphLibName = "midnight.markup.idiomorph"

// The markup runtime: its main module, and the ones that requires.
var (
	//go:embed lib/markup.lua
	markupLibSource string
	//go:embed lib/markup/node.lua
	markupNodeSource string
	//go:embed lib/markup/json.lua
	markupJSONSource string
	//go:embed lib/markup/css.lua
	markupCSSSource string
	//go:embed lib/markup/client.lua
	markupClientSource string
	//go:embed lib/markup/boundary.lua
	markupBoundarySource string
	//go:embed lib/markup/idiomorph.lua
	markupMorphLibSource string
)

// MarkupMorphJS returns the vendored idiomorph script (what
// `require('midnight.markup.idiomorph')` returns), which defines
// window.Idiomorph. For tools that morph pages outside the markup client (ex.
// a dev server's reloads).
var MarkupMorphJS = sync.OnceValue(func() string {
	_, js, _ := strings.Cut(markupMorphLibSource, "return [=[")
	js, _, _ = strings.Cut(js, "]=]")
	return js
})

// MarkupMountedJS is a js expression that's true on a page the markup client
// is mounted on (one w/ actions). Its lua state lives on the server for that
// page load, so a tool that re-renders the page (ex. a dev server's reloads)
// should reload it instead of re-fetching and morphing it.
//
// (window.midnight alone can be an element with id="midnight", browsers put
// those on window)
const MarkupMountedJS = `typeof window.midnight?.rpc === 'function'`

// An embedded lua module. It's compiled once, and its (immutable) bytecode is
// shared by every state that requires it.
type embeddedLib struct {
	name, source string
	// native returns the module's arg (`...`), if any
	native func(*LState) LValue
	once   sync.Once
	proto  *FunctionProto
	err    error
}

func (lib *embeddedLib) compiled() (*FunctionProto, error) {
	lib.once.Do(func() {
		chunk, err := parse.Parse(strings.NewReader(lib.source), lib.name)
		if err != nil {
			lib.err = err
			return
		}
		lib.proto, lib.err = Compile(chunk, lib.name)
	})
	return lib.proto, lib.err
}

func (lib *embeddedLib) preload(L *LState) {
	L.PreloadModule(lib.name, func(L *LState) int {
		proto, err := lib.compiled()
		if err != nil {
			L.RaiseError("%s", err.Error())
		}
		L.Push(L.NewFunctionFromProto(proto))
		if lib.native != nil && !markupLuaOnly {
			L.Push(lib.native(L))
			L.Call(1, 1)
		} else {
			L.Call(0, 1)
		}
		return 1
	})
}

// markupLuaOnly turns the Go helpers off, to test the lua versions.
var markupLuaOnly bool

// markupNative is the Go helpers of the markup runtime (`...` in
// lib/markup.lua, which has lua versions of each).
func markupNative(L *LState) LValue {
	native := L.NewTable()
	native.RawSetString("join", L.NewFunction(markupJoin))
	native.RawSetString("shell", L.NewFunction(markupShell))
	native.RawSetString("h", L.NewFunction(markupHNew))
	native.RawSetString("renderer", L.NewFunction(markupRendererNew))
	return native
}

// markupJoin(buf, skip) joins a render's buffer (strings, and child
// components' buffers) into html, w/o the `data-midnight` attributes of the
// buffers in skip (if it's a table: buffer -> the attribute's index). See
// flatten in lib/markup.lua.
func markupJoin(L *LState) int {
	buf := L.CheckTable(1)
	skip, _ := L.Get(2).(*LTable)
	var b strings.Builder
	b.Grow(joinedLen(buf))
	joinInto(&b, buf, skip)
	L.Push(LString(b.String()))
	return 1
}

// markupShell(buf, children) joins a buffer w/ its child components' buffers
// (at the indices in children: index -> component id) replaced by
// `<!--id-->`. See shell in lib/markup.lua.
func markupShell(L *LState) int {
	buf, children := L.CheckTable(1), L.CheckTable(2)
	var b strings.Builder
	n := buf.Len()
	for i := 1; i <= n; i++ {
		if id, ok := children.RawGetInt(i).(LString); ok {
			b.WriteString("<!--")
			b.WriteString(string(id))
			b.WriteString("-->")
			continue
		}
		switch part := buf.RawGetInt(i).(type) {
		case LString:
			b.WriteString(string(part))
		case LNumber:
			b.WriteString(part.String())
		}
	}
	L.Push(LString(b.String()))
	return 1
}

// joinedLen is how long a buffer is joined, w/ all of its attributes.
func joinedLen(buf *LTable) int {
	size := 0
	n := buf.Len()
	for i := 1; i <= n; i++ {
		switch part := buf.RawGetInt(i).(type) {
		case LString:
			size += len(part)
		case *LTable:
			size += joinedLen(part)
		}
	}
	return size
}

func joinInto(b *strings.Builder, buf, skip *LTable) {
	attr := -1
	if skip != nil {
		if i, ok := skip.RawGet(buf).(LNumber); ok {
			attr = int(i)
		}
	}
	n := buf.Len()
	for i := 1; i <= n; i++ {
		switch part := buf.RawGetInt(i).(type) {
		case LString:
			if i != attr {
				b.WriteString(string(part))
			}
		case *LTable:
			joinInto(b, part, skip)
		case LNumber:
			b.WriteString(part.String())
		}
	}
}

var markupLibs = []*embeddedLib{
	{name: MarkupLibName, source: markupLibSource, native: markupNative},
	{name: MarkupLibName + ".node", source: markupNodeSource},
	{name: MarkupLibName + ".json", source: markupJSONSource},
	{name: MarkupLibName + ".css", source: markupCSSSource},
	{name: MarkupLibName + ".client", source: markupClientSource},
	{name: MarkupLibName + ".boundary", source: markupBoundarySource},
	{name: MarkupMorphLibName, source: markupMorphLibSource},
}

// OpenMarkup registers the markup runtime in package.preload, so it's loaded (once
// per state) by `require('midnight.markup')`.
func OpenMarkup(L *LState) int {
	for _, lib := range markupLibs {
		lib.preload(L)
	}
	L.PreloadModule(MarkupLibOldName, func(L *LState) int {
		L.Push(L.GetGlobal("require"))
		L.Push(LString(MarkupLibName))
		L.Call(1, 1)
		return 1
	})
	return 0
}
