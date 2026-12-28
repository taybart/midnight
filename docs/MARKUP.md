# Markup

Midnight has JSX style elements for writing HTML, and a small
runtime (`midnight.markup`) that renders it to HTML: components, scoped styles, and
(w/ a host that keeps state between requests, like the [`pages`](PAGES.md)
package or [rest](https://github.com/taybart/rest)'s `page` handlers)
interactive pages.

```midnight
local { css, state } = require('midnight.markup')

local s = css({ counter = { display = 'flex', gap = '.5rem' } })

local Counter = (props) -> {
  local st = state({ count = props.start || 0 })
  return <div class={s.counter}>
    <button onclick={() -> { st.count -= 1 }}>-</button>
    <span>{st.count}</span>
    <button onclick={() -> { st.count += 1 }}>+</button>
  </div>
}

return () -> <html>
  <head><title>counters</title></head>
  <body><Counter/><Counter start={10}/></body>
</html>
```

- [Running it](#running-it)
- [Syntax](#syntax)
- [Rendering](#rendering)
- [Components](#components)
- [Scoped styles](#scoped-styles)
- [Interactive pages](#interactive-pages)
- [Runtime API](#runtime-api)
- [Portability](#portability)
- [Tooling](#tooling)

## Running it

Markup is part of the language, so there's nothing to enable:

```sh
midnight page.mn                                 # run
midnight compile .                               # compile to lua (runs on any lua, see Portability)
midnight compile -markup-factory harmony.h .     # w/ another factory (see below)
```

```go
L := lua.NewState(lua.Options{Midnight: parse.MidnightOptions{MarkupFactory: "harmony.h"}})
```

`<` only starts an element where a value can start (ex. after `=`, `(`, `,`,
`return`, or another element). After anything that ends a value (a name,
number, string, `)`, `]`, `}`), it's the less than operator, so `a <b` and
`f() < x` are comparisons. `require('midnight.jsx')` is the runtime's old name,
and still works for now.

## Syntax

Elements are lowered to calls of `h(tag, props, ...children)`, like JSX's
classic runtime:

| midnight | lua |
|---|---|
| `<div class="card" id={id}>hi {name}</div>` | `h('div', { class = 'card', id = id }, 'hi ', name)` |
| `<input disabled/>` | `h('input', { disabled = true })` |
| `<Card {...props} title="x"/>` | `h(Card, <props merged left to right>)` |
| `<ui.Button/>` | `h(ui.Button, {})` |
| `<>a {b}</>` | `h(nil, nil, 'a ', b)` |

- **Tags**: lowercase names, and names w/ `-` or `:` (`my-el`, `svg:path`),
  are HTML elements (strings). Capitalized and dotted names are components
  (expressions). A component that's `nil` (ex. not imported) is an error,
  not an empty fragment: components always get props (`{}` w/o attributes).
- **Attributes**: names can have `-`, `:`, `.`, and start w/ `@` or `:`
  (`hx-post`, `@click`, `x-on:click.prevent`). Values are midnight strings (so
  `class="btn {kind}"` interpolates), `{expressions}`, or nothing (`true`).
  `{...spread}` merges a table (nil is ignored).
- **Children**: text, `{expressions}`, and elements. Text is cleaned up like
  JSX: lines are trimmed, whitespace only lines are dropped, and the rest are
  joined w/ a space. HTML entities (`&nbsp;`, `&mdash;`, `&#123;`, ...) are
  decoded. `{}` and `{--[[ comments ]]}` are ignored (a `--` comment would
  run to the end of the line, past the `}`).
- **`<style>` and `<script>`** contain raw text, like HTML: no `{...}`
  expressions, whitespace cleanup, or entities, so css / js can be written as
  is.
- **JSON scripts**: a `<script type="application/json">` holds one
  `{expression}`, encoded as JSON when it's rendered, so a page can hand data
  to its js (`<script type="application/json" id="d">{data}</script>`, or
  `<Data id="d" value={data}/>`). A `<script type="importmap">` can too (ex.
  `{{ imports = { ['@lib'] = LIB_URL } }}`, to share a versioned url with a
  `modulepreload`), or hold JSON text, which is kept as is.
- **Where elements start**: a `<` followed by a name (or `>`) starts an element
  wherever an expression can start, so after a name, number, string, `)`,
  `]`, or `}` it's still a comparison (`a < b`, `f()<2`, `t[1]<3`).
- An expression in `{...}` is truncated to one value (like parentheses).

### The factory

Elements call `h`: whatever `h` is in scope (ex. `local { h } =
require('midnight.markup')`). If there's no `h`, it's imported automatically (once, at
the top of the file, like JSX's automatic runtime), so files w/ elements don't
need any imports.

`-markup-factory name` (`MidnightOptions.MarkupFactory`) uses another function
instead, ex. `-markup-factory harmony.h` or `-markup-factory React.createElement`.

## Rendering

`render(node)` renders to an HTML string, `document(node)` to a whole page
(w/ `<!DOCTYPE html>`, scoped styles, and the client script of interactive
pages).

- Text and attribute values are escaped. `raw(html)` is trusted HTML, rendered
  as is.
- `nil`, `false`, and `true` render nothing (`{cond && <b/>}`). Lists (ex. from
  `map`) render each item.
- Attributes are rendered sorted (so output is deterministic). `false` / `nil`
  attributes are left out. `class` can be a table (`{ 'btn', active = on }`),
  as can `style` (`{ color = 'red', ['font-size'] = '2em' }`). For composing
  conditional or nested class names (ex. `class={cx('btn', active && 'on')}`),
  see `cx(...)`. Functions are left out (unless they're actions, see below).
- Void elements (`<br>`, `<img>`, ...) can't have children. The text of
  `<script>` and `<style>` isn't escaped.

## Components

A component is a function from props to an element (or anything renderable).
`props.children` has its children.

```midnight
local Card = (props) -> <section class="card">
  <h2>{props.title}</h2>
  {props.children}
</section>

<Card title="hi"><p>body</p></Card>
```

Components run when they're rendered (top down, parents first), not when the
element is created. Calling one as a plain function (`Card(props)`) renders it
inline, as part of the caller.

### State

`state(init)` returns a table that's kept between renders of a component
instance (ex. across actions on an interactive page). `init` (a table, or a
function returning one) is only used the first time.

```midnight
local Counter = (props) -> {
  local s = state({ count = props.start || 0 })
  return <button onclick={() -> { s.count += 1 }}>{s.count}</button>
}
```

Instances are identified by their position in the tree (and which component
they are), so call `state` the same way on every render (not conditionally).
`{cond && <X/>}` keeps its place even when it renders nothing, so it doesn't
move the components after it. In lists, give items a `key` (`<Item
key={item.id}/>`) so their state follows them when the list changes. State of
components that are no longer rendered is dropped.

## Scoped styles

`css(rules)` turns lua tables into css, w/ class names generated from a hash of
the rules, and returns the class names by name:

```midnight
local s = css({
  card = {
    padding = '1rem',
    background_color = '#222',             -- or backgroundColor
    ['&:hover'] = { border_color = 'gold' }, -- `&` is the class
    ['&.big, &:focus'] = { padding = '2rem' },
    ['$title'] = { margin = 0 },           -- `$name` is another class from this css()
    img = { width = '100%' },              -- descendants
    ['@media (max-width: 600px)'] = { padding = '.5rem' },
  },
  title = { color = 'gold' },
})

<section class={s.card}><h2 class={s.title}>hi</h2></section>
```

- Property names in snake_case or camelCase become kebab-case. Values are used
  as is (`2` is `2`, not `2px`).
- Class names (ex. `card-1x9f3k`) only depend on the rules, so they're the same
  in every state and process.
- `document` puts all the styles in a `<style>` in the `<head>` (adding one to
  an `<html>` w/o it, or at the start of a page w/o `<html>`). `styles()` returns them, to put them somewhere else (ex. in a shadow
  root, w/ `render`).
- A top-level key starting w/ `@` is an at-rule of its own, ex. keyframes:
  `['@keyframes drift'] = { from = { opacity = 0 }, ['50%'] = { opacity = 1 } }`.
  Its name isn't hashed (so pick one that won't collide), and it isn't
  returned as a class name.
- Call `css` at the top of a module (it's cheap to call in a component too:
  the same rules are only added once). For per-instance values, use the
  `style` attribute.

## Loading and errors

`<Loading>` shows a fallback until its children are rendered, and `<Errored>` shows
one if they fail:

```midnight
local { Loading, Errored } = require('midnight.markup')

local Stories = () -> {
  local stories = fetch_stories()   -- slow
  return <ul>{map(stories, (s) -> <li>{s.title}</li>)}</ul>
}

<Errored fallback={<p>couldn't load the stories</p>}>
  <Loading fallback={<Spinner/>}><Stories/></Loading>
</Errored>
```

- What's slow has to run in a component (or function) in the `<Loading>`. The page's
  script runs before anything is rendered, so nothing can be sent while it waits.
- **`<Loading>`** needs a host that can send a page in parts (the [`pages`](PAGES.md)
  package and rest do): the page is sent w/ fallbacks, and the content follows in the
  same response. If the whole page is ready in 50ms, it's just sent. In any other render
  (`render`, `document`, actions), it renders its children, w/o the fallback.
- Several `<Loading>`s are rendered one after another, in order.
- **`<Errored>`**'s fallback is an element, or a function that gets the error
  (`(e) -> <p>{e}</p>`, careful: it can have source in it). It handles errors of
  everything in it, also in a `<Loading>` after the page was sent.
- Pages w/ actions are always sent whole. If the only actions are in a slow `<Loading>`,
  that's found out too late: the page reloads once, and isn't sent in parts after that.
- Functions in a `<Loading>`'s fallback aren't actions. `<Loading>` doesn't work in
  `<head>`.

## Custom elements

Behavior on the client is plain js, as [custom elements](https://developer.mozilla.org/en-US/docs/Web/API/Web_components/Using_custom_elements).
`elements(src, tags)` returns components for the elements of a js module (a
library), by name:

```midnight
-- elements.mn: the page's element library
local { elements } = require('midnight.markup')
return elements('/static/elements.js', {
  CopyButton = 'got-copy',
  BlameButton = 'got-blame',
})
```

```js
// /static/elements.js: exports each element's class under its name
export { default as CopyButton } from './elements/copy-button.js'
export { default as BlameButton } from './elements/blame-button.js'
```

```midnight
local { CopyButton } = require('elements')
<CopyButton src={url}><button>copy</button></CopyButton>
```

- The components render their tag, w/ their props as attributes, and their
  children (rendered by the server, so the element can wire them up).
- A page that uses any of a library's elements loads it once: `document` adds
  a `<script type="module">` to the `<head>` (after any importmap there), which
  imports the library and registers all of its elements. `scripts()` returns
  them, to put them somewhere else. Pages w/o elements load nothing.
- A class w/ a static `register(tag)` (ex. a base class that also adds its
  styles) is registered w/ it, others w/ `customElements.define`. A name the
  module doesn't export is an error in the browser's console.
- Tags have to be valid custom element names (lowercase, w/ a `-`), or
  `elements` errors. The tag is only named here, so the js doesn't need it.
- On interactive pages, a library that's only used after an action isn't
  loaded (updates don't run scripts): use one of its elements on the first
  render.

## Interactive pages

On a mounted page, functions in `on*` attributes (`onclick`, `onClick`, and
`on:click` are all `click`) become actions: the event calls the server, which
runs the function and sends back what changed.

```midnight
local { mount, dispatch, document } = require('midnight.markup')

-- the page
document(mount(() -> <App/>, { rpc = '/actions', headers = { ['X-State'] = id } }))

-- the rpc endpoint (POST, json body { id, data }); returns { headers, body }
dispatch(body.id, body.data)
```

W/o `rpc`, actions POST to the page's own url (`location.pathname +
location.search`, as the browser sees it), so the host can handle them w/
the same route as the page, even behind a proxy that rewrites paths.

The host has to run the page and its actions in the same lua state (the
[`pages`](PAGES.md) package does all of this). From there:

- **Events**: an action gets a summary of the browser event: `{ type, value,
  checked, key, form }` (`value` of inputs, `checked` of checkboxes / radios,
  `key` of keyboard events, and the fields of a submitted `form`). Submitting a
  form doesn't navigate.
- **Updates**: after an action, the page is rendered again, and only the
  components whose own markup changed are sent (as `<template
  data-midnight-target="id">`, matched to `data-midnight` attributes on the page). The
  whole page is sent when something outside of a component changed, when the
  changed component's root is `<html>` / `<head>` / `<body>`, or when there are
  new styles. Nothing changed is an empty response. A page w/o actions
  never gets updates, so it has no `data-midnight` attributes (and no client
  script).
- **Morphing**: updates are applied w/
  [idiomorph](https://github.com/bigskysoftware/idiomorph) (vendored as
  `midnight.markup.idiomorph`, and inlined in the page), so focus, selection, and
  what's being typed survive. Except after a submit: the form's values were
  sent, so its inputs take what the server rendered (ex. `<input name="item"/>`
  is cleared, `value={st.item}` keeps it), whether it was submitted w/ Enter or
  a button. `mount`'s `morph` option can be a url to load it from instead, or
  `false` to replace elements.
- **Ordering and errors**: actions are sent one at a time, in order. A 410
  response (ex. the server's state for the page is gone) reloads the page.
- **Rendering in actions**: `render(node)` (or `tostring(node)`) in an action
  makes a fragment of its own, ex. to publish over a websocket. It doesn't
  affect the page or its state. Functions in its `on*` attributes are left out.
- Pages w/o any actions are static: no client script (`is_interactive()` is
  false).

## Runtime API

`require('midnight.markup')`:

| | |
|---|---|
| `h(tag, props, ...)` | element (`tag` string), component (function), or fragment (nil) |
| `render(node)` | HTML string |
| `document(node)` | `<!DOCTYPE html>` page, w/ styles (and the client script of interactive pages) |
| `<Meta title description url image .../>` | `<head>` boilerplate: charset, viewport, `<title>`, description, canonical, og / twitter tags (also `image_alt`, `site_name`, `type`, `twitter`, `theme_color`, `icon`, `viewport={false}`; children go after) |
| `raw(html)` | trusted HTML, rendered as is |
| `map(list, fn)` | list of `fn(value, index)` |
| `escape(s)` | HTML escaped string |
| `cx(...)` | joins class names (strings/numbers kept, `false`/`nil` dropped, tables flattened) |
| `is_element(v)` | whether `v` was built by `h` |
| `state(init)` | state of the component being rendered |
| `css(rules)` | scoped styles, returns class names |
| `styles()` | all styles, as a `<style>` (or `''`) |
| `elements(src, tags)` | components for the custom elements of a js module, by name (see above) |
| `scripts()` | the module scripts of the element libraries used in the last render (or `''`) |
| `mount(root, { rpc, headers, morph })` | makes `root()` the interactive page (actions POST to `rpc`, or the page's own url), returns `root()` |
| `dispatch(id, data)` | runs an action, returns `{ headers, body }` (what changed) |
| `<Errored fallback>` | its children, or the fallback if they fail (see above) |
| `<Loading fallback>` | its children, w/ the fallback until they're ready if the page is sent in parts (see above) |
| `errors()` | the errors `<Errored>`s handled in the last render (a page w/ any shouldn't be cached) |
| `stream(node)` | renders the mounted page in parts, for hosts (see `pages/stream.go`) |
| `is_interactive()` | whether the last render of the mounted page had actions |
| `session()` | a page of its own (state and actions), for hosts serving many pages from one state (see below) |
| `s:render(root)` | renders `root()` (or a node) w/ the session's state, actions as `data-mn-<event>="id"` attributes |
| `s:rerender()` | renders the last root again (ex. after an action) |
| `s:dispatch(id, data)` | runs an action of the last render, `false` if there's no such action (stale) |
| `s:is_interactive()` | whether the session's last render had actions |

### Sessions

`mount` makes one page per lua state, which is what a host that runs a state
per page (like rest) wants. A host that serves many pages from one state (ex.
a chat bot's panel for each of its viewers) uses a `session()` per page
instead: each has its own component state and actions, and the host keeps
them by whatever identifies the page.

Sessions render actions as `data-mn-<event>="id"` attributes (`data-mn-click`,
`data-mn-submit`, ...) and never include a client script, so they survive
html sanitizers (which drop `on*` attributes) and the host's own client does
the rest: find the attribute for an event, send `{ type, value, checked, key,
form }` (like `mount`'s client), `dispatch` it, and `rerender`.

Rendering isn't reentrant across sessions: render one at a time (a host that
runs actions concurrently has to serialize renders).

## Portability

Only the syntax is midnight specific. The runtime is plain lua (5.1 to 5.5,
LuaJIT), so `midnight compile` output runs anywhere w/ the runtime on
`package.path`:

```
midnight/markup.lua    -- lib/markup.lua
midnight/markup/*.lua  -- lib/markup/*.lua (idiomorph.lua is optional: w/o it, pages load idiomorph from a cdn)
```

midnight preloads all of them (and compiles them once per process), and renders
plain elements in Go (`midnight_markup_render.go`), which is faster. The lua
version has to render the same html: a change to how elements render goes in
both, and the tests run (and compare) both.

## Tooling

- `midnight lint` and `midnight fmt` support it (`fmt` keeps elements as
  written).
- [tree-sitter-midnight](https://github.com/taybart/tree-sitter-midnight) always parses
  it (w/ highlights, indents, and css / js injected into `<style>` /
  `<script>`).
