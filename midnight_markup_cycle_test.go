package lua

import (
	"strings"
	"testing"
)

// Markup that contains itself is an error, not a stack overflow (which would
// end the process), and doesn't break later renders.
func TestMarkupCycles(t *testing.T) {
	L := NewState()
	defer L.Close()
	for _, expr := range []string{
		`<p>{k}</p>`,
		`<p class={k}>x</p>`,
		`<Comp>{k}</Comp>`,
		`<p>{lazy}</p>`,
	} {
		err := L.DoMidnightString(`
			local { render } = require('midnight.markup')
			local k = {}
			k[1] = k
			local lazy
			lazy = () -> lazy
			local Comp = (props) -> <b>{props.children}</b>
			render(` + expr + `)
		`)
		// (the lua renderer stops at the end of lua's call stack)
		if err == nil || !strings.Contains(err.Error(), "does something contain itself?") && !strings.Contains(err.Error(), "stack overflow") {
			t.Errorf("%s: got %.200v", expr, err)
		}
	}

	err := L.DoMidnightString(`
		local { render } = require('midnight.markup')
		-- the same list twice isn't a cycle
		local twice = { 'a', <i>b</i> }
		local html = render(<p class={{ 'x', { y = true } }}>{twice}{twice}</p>)
		assert(html == '<p class="x y">a<i>b</i>a<i>b</i></p>', html)
		local deep = 'x'
		for _ = 1, 50 { deep = <b>{deep}</b> }
		assert(#render(deep) == 50 * 7 + 1)
		-- siblings don't add up
		local many = {}
		for i = 1, 20000 { many[i] = <b class={{ 'c' }}>{() -> 'x'}</b> }
		render(<p>{many}</p>)
	`)
	if err != nil {
		t.Error(err)
	}
}
