package lua

import (
	"strings"
	"testing"
)

// css turns tables into scoped styles.
func TestMidnightMarkupCSS(t *testing.T) {
	L := NewState()
	defer L.Close()
	source := `local markup = require('midnight.markup')
local s = markup.css({
  card = {
    padding = '1rem',
    backgroundColor = '#222',
    border_top_width = 2,
    ['&:hover'] = { borderColor = 'gold' },
    ['&.big, &:focus'] = { padding = '2rem' },
    ['$title'] = { margin = 0 },
    img = { width = '100%' },
    ['@media (max-width: 600px)'] = { padding = '.5rem', ['&:hover'] = { color = 'red' } },
  },
  title = { color = 'gold' },
})
local again = markup.css({ title = { color = 'gold' }, card = {
  padding = '1rem', backgroundColor = '#222', border_top_width = 2,
  ['&:hover'] = { borderColor = 'gold' }, ['&.big, &:focus'] = { padding = '2rem' },
  ['$title'] = { margin = 0 }, img = { width = '100%' },
  ['@media (max-width: 600px)'] = { padding = '.5rem', ['&:hover'] = { color = 'red' } },
} })
local other = markup.css({ title = { color = 'red' } })
return s.card, s.title, again.card, other.title, markup.styles(), markup.render(<p class={s.card}/>), markup.document(<html><head><title>t</title></head><body/></html>), markup.document(<p/>), markup.document(<html lang="en"><body/></html>)`
	if err := L.DoMidnightString(source); err != nil {
		t.Fatal(err)
	}
	card, title, again, other := L.Get(-9).String(), L.Get(-8).String(), L.Get(-7).String(), L.Get(-6).String()
	styles, rendered, doc, bare, noHead := L.Get(-5).String(), L.Get(-4).String(), L.Get(-3).String(), L.Get(-2).String(), L.Get(-1).String()
	if !strings.HasPrefix(noHead, `<!DOCTYPE html><html lang="en"><head><style data-midnight-css>`) || !strings.HasSuffix(noHead, "</style></head><body></body></html>") {
		t.Errorf("document w/ html but no head\n%s", noHead)
	}

	h := strings.TrimPrefix(card, "card-")
	if card == "card-" || title != "title-"+h || again != card || other == title {
		t.Fatalf("names: %s %s %s %s", card, title, again, other)
	}
	c, ti := "."+card, "."+title
	want := strings.Join([]string{
		c + " { background-color: #222; border-top-width: 2; padding: 1rem; }",
		c + " " + ti + " { margin: 0; }",
		c + ".big, " + c + ":focus { padding: 2rem; }",
		c + ":hover { border-color: gold; }",
		"@media (max-width: 600px) { " + c + " { padding: .5rem; } " + c + ":hover { color: red; } }",
		c + " img { width: 100%; }",
		ti + " { color: gold; }",
	}, "\n")
	if !strings.Contains(styles, want) {
		t.Errorf("styles\n%s\nwant\n%s", styles, want)
	}
	if strings.Count(styles, ti+" { color: gold; }") != 1 {
		t.Errorf("duplicate sheet\n%s", styles)
	}
	if rendered != `<p class="`+card+`"></p>` {
		t.Errorf("render (no styles): %s", rendered)
	}
	if !strings.Contains(doc, "<title>t</title><style data-midnight-css>") || !strings.Contains(doc, "</style></head>") {
		t.Errorf("document w/ head\n%s", doc)
	}
	if !strings.HasPrefix(bare, "<!DOCTYPE html><style data-midnight-css>") || !strings.HasSuffix(bare, "</style><p></p>") {
		t.Errorf("document w/o head\n%s", bare)
	}
}

// A top-level `@` key (keyframes) is emitted as its own at-rule, unhashed,
// and isn't a class name.
func TestMidnightMarkupCSSKeyframes(t *testing.T) {
	L := NewState()
	defer L.Close()
	source := `local markup = require('midnight.markup')
local s = markup.css({
  ['@keyframes drift'] = { from = { opacity = 0 }, ['50%'] = { opacity = 1, transform = 'translateY(-4px)' } },
  zz = { animation = 'drift 2s infinite' },
})
return s.zz, s['@keyframes drift'] == nil, markup.styles()`
	if err := L.DoMidnightString(source); err != nil {
		t.Fatal(err)
	}
	zz, noName, styles := L.Get(-3).String(), L.Get(-2), L.Get(-1).String()
	if noName != LTrue {
		t.Errorf("an at-rule shouldn't be a class name")
	}
	want := "@keyframes drift { 50% { opacity: 1; transform: translateY(-4px); } from { opacity: 0; } }\n." + zz + " { animation: drift 2s infinite; }"
	if !strings.Contains(styles, want) {
		t.Errorf("styles\n%s\nwant\n%s", styles, want)
	}
}

// New styles after the page was sent need the whole page.
func TestMidnightMarkupCSSDispatch(t *testing.T) {
	L := NewState()
	defer L.Close()
	source := midnightMarkupActionsPrelude + `local fancy = false
local Btn = () -> {
  local s = fancy && markup.css({ fancy = { color = 'gold' } }) || markup.css({ plain = { color = 'gray' } })
  return <button class={s.fancy || s.plain} onclick={() -> { fancy = !fancy }}>x</button>
}
local page = markup.document(markup.mount(() -> <main><Btn/></main>, { rpc = '/', morph = false }))
local id = ids(page)[1]
local first = markup.dispatch(id).body  -- new css: whole page
local second = markup.dispatch(id).body -- back to plain (already sent): fragment
local third = markup.dispatch(id).body  -- fancy again (already sent): fragment
return first, second, third`
	if err := L.DoMidnightString(source); err != nil {
		t.Fatal(err)
	}
	first, second, third := L.Get(-3).String(), L.Get(-2).String(), L.Get(-1).String()
	if !strings.HasPrefix(first, "<!DOCTYPE html><style data-midnight-css>") || !strings.Contains(first, "color: gold") {
		t.Errorf("first\n%s", first)
	}
	if !strings.HasPrefix(second, "<template") || !strings.HasPrefix(third, "<template") {
		t.Errorf("second / third\n%s\n%s", second, third)
	}
}
