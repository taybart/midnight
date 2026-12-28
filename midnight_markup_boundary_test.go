package lua

import "testing"

// <Errored> and <Loading> in renders that aren't streamed (see
// pages/stream_test.go for ones that are).
func TestMarkupBoundaries(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"ok":              {`return render(<Errored fallback="no"><b>x</b></Errored>)`, `<b>x</b>`},
		"element":         {`return render(<ul><Errored fallback={<i>no</i>}><b>x<Bad/></b></Errored></ul>)`, `<ul><i>no</i></ul>`},
		"function":        {`return render(<Errored fallback={(e) -> <i>{e}</i>}><Bad/></Errored>)`, `<i>bad</i>`},
		"no fallback":     {`return render(<p><Errored><Bad/></Errored></p>)`, `<p></p>`},
		"after":           {`return render(<div><Errored fallback="no"><p><Bad/></p></Errored><b>after</b></div>)`, `<div>no<b>after</b></div>`},
		"bad fallback":    {`return render(<Errored fallback="outer"><Errored fallback={<Bad/>}><Bad/></Errored></Errored>)`, `outer`},
		"not handled":     {`return tostring(select(2, pcall(render, <Errored fallback={<Bad/>}><Bad/></Errored>)))`, `bad`},
		"errors":          {`render(<Errored><Bad/></Errored>); local n = #errors(); render(<b/>); return n .. ' ' .. #errors()`, `1 0`},
		"loading":         {`return render(<p><Loading fallback="wait"><b>x</b></Loading></p>)`, `<p><b>x</b></p>`},
		"loading error":   {`return render(<Errored fallback="no"><Loading fallback="wait"><Bad/></Loading></Errored>)`, `no`},
		"failed actions":  {`mount(() -> page, {}); render(<Errored fallback="no"><button onclick={() -> {}}/><Bad/></Errored>); return tostring(is_interactive())`, `false`},
		"working actions": {`mount(() -> page, {}); render(<Errored fallback="no"><button onclick={() -> {}}/></Errored>); return tostring(is_interactive())`, `true`},
		"tostring while streaming": {`mount(() -> page, {})
			local T = () -> raw(tostring(<Loading fallback="wait"><b>x</b></Loading>))
			local s = stream(<p><T/><Loading fallback="w"><T/></Loading></p>)
			local shell = s:shell(); s:step(); return shell .. s:document()`,
			`<!DOCTYPE html><p><b>x</b><!--mn:1-->w<!--/mn:1--></p><!DOCTYPE html><p><b>x</b><b>x</b></p>`},
	} {
		t.Run(name, func(t *testing.T) {
			L := NewState()
			defer L.Close()
			fn, err := L.LoadMidnightString(`
local { render, Errored, Loading, errors, mount, is_interactive, stream, raw } = require('midnight.markup')
local Bad = () -> error('bad', 0)
local page = <b/>
` + c.src)
			if err != nil {
				t.Fatal(err)
			}
			L.Push(fn)
			if err := L.PCall(0, 1, nil); err != nil {
				t.Fatal(err)
			}
			if got := L.Get(-1).String(); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

// Actions in boundaries work, and a component in one is updated on its own.
func TestMarkupBoundaryActions(t *testing.T) {
	L := NewState()
	defer L.Close()
	fn, err := L.LoadMidnightString(`
local { document, mount, dispatch, state, Errored, Loading } = require('midnight.markup')
local fail = false
local Counter = () -> {
  local s = state({ n = 0 })
  return <button onclick={() -> { s.n += 1 }}>n{s.n}</button>
}
local Fails = () -> { if fail { error('x') }; return <i>fine</i> }
local App = () -> <html><body>
  <Errored fallback={<b>failed</b>}><Loading fallback="w"><Counter/></Loading><Fails/></Errored>
  <a onclick={() -> { fail = !fail }}>f</a>
</body></html>
local html = document(mount(() -> <App/>, {}))
local id = html:match("<button[^>]*rpc%(.-(r[^&']+)")
local flip = html:match("<a[^>]*rpc%(.-(r[^&']+)")
local one = dispatch(id, {}).body
assert(one:match('^<template') && one:match('n1</button></template>$'), one)
assert(dispatch(flip, {}).body:find('<b>failed</b>', 1, true))
assert(dispatch(flip, {}).body:find('>fine</i>', 1, true))
return 'ok'
`)
	if err != nil {
		t.Fatal(err)
	}
	L.Push(fn)
	if err := L.PCall(0, 1, nil); err != nil {
		t.Fatal(err)
	}
}
