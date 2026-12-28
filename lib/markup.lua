-- midnight.markup: runtime for midnight's markup elements.
--
-- Elements are lowered to calls of `h(tag, props, ...children)`:
--
--   local { h, render } = require('midnight.markup')
--   print(render(<p class="greeting">hello {name}!</p>))
--
-- `h` builds a tree of nodes, which `render` turns into an HTML string. Text
-- and attribute values are escaped; use `raw` for trusted HTML.
--
-- Plain Lua (5.1+), so it also works w/ the output of `midnight compile`.

local node = require('midnight.markup.node')
local json = require('midnight.markup.json')
local css = require('midnight.markup.css')
local client = require('midnight.markup.client')

-- Go helpers midnight passes when it loads this module (w/ plain `require`,
-- `...` is the module name, and lua versions are used instead).
local native = type((...)) == 'table' and (...) or {}

if native.h then
  node.h = native.h(node.Node)
end

local Node, Raw, Json = node.Node, node.Raw, json.Json
local escape, sorted_keys, js_string = node.escape, node.sorted_keys, node.js_string
local style_value, class_value = node.style_value, node.class_value
local define_vars, is_json_script = json.define_vars, json.is_json_script
local sheets = css.sheets

-- The public functions of the modules this is made of (the rest are below).
local M = {
  h = node.h, raw = node.raw, is_element = node.is_element, map = node.map,
  escape = node.escape, cx = node.cx, Meta = node.Meta,
  json = json.json, json_text = json.json_text, array = json.array,
  object = json.object, Data = json.Data,
  css = css.css, styles = css.styles,
}

local VOID = {
  area = true, base = true, br = true, col = true, embed = true, hr = true,
  img = true, input = true, link = true, meta = true, param = true,
  source = true, track = true, wbr = true,
}

-- Elements whose text content is not HTML (so it isn't escaped).
local RAW_TEXT = { script = true, style = true }

-- What's kept for a page between renders. `mount` / `dispatch` use the
-- default one; each `session()` has its own, so one lua state can serve many
-- pages (ex. a bot's panel for each of its viewers).
local function new_page()
  return {
    -- functions in `on*` attributes, by id (see below)
    actions = {},
    -- { root = fn, rpc = url, headers = {}, morph = { inline | src } | false,
    --   attrs = 'data' (sessions: actions as `data-mn-<event>` attributes) }
    mounted = nil,
    -- instances of components w/ state, by id (see below): id -> { hooks = {} }
    instances = {},
    -- `rendered` of the last (outermost) render, and the root's shell
    last_render = nil,
    -- sheets in the last document of the mounted page
    sent_sheets = 0,
    -- errors that an <Errored> handled in the last render
    errors = {},
  }
end
-- The page being rendered.
local P = new_page()

-- Whether a render is a fragment of its own instead of the page: set while
-- actions and root functions run (see `detached`), which can render (ex.
-- `tostring(<b/>)`) w/o being part of the page's render.
local fragments = false

-- with_page(page, is_fragments, fn, ...) returns `fn(...)`, w/ `page` as the
-- page being rendered.
local function with_page(page, is_fragments, fn, ...)
  local previous, previous_fragments = P, fragments
  P, fragments = page, is_fragments
  local ok, result = pcall(fn, ...)
  P, fragments = previous, previous_fragments
  if not ok then
    error(result, 0)
  end
  return result
end

-- detached calls `fn`, w/ any renders in it on pages of their own, so they
-- don't reset the current page's state and actions.
local function detached(fn, ...)
  return with_page(P, true, fn, ...)
end

-- Actions (see `mount`): functions in `on*` attributes, by id. Ids are the
-- id of the component they're in and their position in it (ex. `r:1.2:3#1`),
-- so they don't change when other components do.

-- `onclick`, `onClick`, and `on:click` are all `click`.
local function event_name(key)
  local event = key:match('^on:(.+)$') or key:match('^on(%a.*)$')
  return event and event:lower()
end

-- Component instances. Each component rendered gets an id from its position
-- in the tree (its parent's id, its index among its siblings or its `key`,
-- and which component it is), which is what its state is kept by (see
-- `state`). Instances that aren't rendered again are dropped after each
-- render.
local libs, lib_seen = {}, {} -- element libraries used in the current render (see `elements`)
local current -- the frame of the component being called (see `state`)
local dispatching = false -- whether the page is rendered by `dispatch`
-- Whether the render is of a mounted page, which keeps track of what each
-- component rendered (others are only html).
local tracked = false

-- What each component rendered in the current render (for `dispatch` to send
-- only what changed): id -> true if the page isn't tracked, or {
--   own,    -- its buffer (see flatten), for its html
--   shell,  -- its html w/ child components replaced by `<!--id-->`, so it
--           -- only changes if the component's own markup does
--   parent, -- id of the parent component ('r' for the root)
--   tag,    -- tag of its root element, if it has one (w/ its id in
--           -- `data-midnight`, so the client can find it)
-- }
local rendered = {}
-- The buffers w/ a `data-midnight` attribute in the current render: buffer ->
-- the attribute's index (see flatten).
local marked = {}
-- `rendered` of the last (outermost) render, and the root's shell

-- The component being rendered (or the root): { id, next_action, children },
-- where children (if it has any) are the indices of child components' html in
-- its buffer. Components also have what `state` needs: { hook, instances }.
local frame

-- Whether what's being rendered is a placeholder (the fallback of a pending
-- <Loading>), so it can't have actions.
local inert = false

-- <Errored> and <Loading> (see markup/boundary.lua), set below.
local boundary

local component_ids = setmetatable({}, { __mode = 'k' })
local next_component_id = 0
local function component_id(fn)
  local id = component_ids[fn]
  if not id then
    next_component_id = next_component_id + 1
    id = next_component_id
    component_ids[fn] = id
  end
  return id
end

-- slot is the path of the `i`th child of `path`.
local function slot(path, i, child)
  if getmetatable(child) == Node and child[2].key ~= nil then
    -- no spaces, ids are space separated in `data-midnight`
    return path .. '.k' .. tostring(child[2].key):gsub('%s', '_')
  end
  return path .. '.' .. i
end

local render_to

-- function_attr is the attribute for a function (`key={value}`), or nil if it
-- isn't an action: functions are event handlers, which only mean something in
-- the browser (see `mount`).
local function function_attr(key, value)
  local event = P.mounted and not inert and event_name(key)
  if not event then
    return nil
  end
  frame.next_action = frame.next_action + 1
  local id = frame.id .. '#' .. frame.next_action
  P.actions[id] = value
  if P.mounted.attrs == 'data' then
    -- for hosts w/ their own client (ex. one that sanitizes the html,
    -- which drops `on*` attributes): the event's action id, nothing to run
    return ' data-mn-' .. event:gsub('[^%w-]', '') .. '="' .. escape(id) .. '"'
  end
  return ' on' .. event .. '="midnight.rpc(' .. js_string(id) .. ', event)"'
end

-- Go versions of these, for plain elements: ones without anything special
-- about their tag, props, or children. They call render_to for the rest (ex.
-- components), so only lua knows about ids, state, and actions.
-- plain_element(buf, node, path, mark) renders a node, w/ the attribute `mark` if
-- it's not nil, and returns mark's index in buf (or true), or false if it
-- didn't render it.
local render_children, plain_element
if native.renderer then
  render_children, plain_element = native.renderer(Node, Raw, Json, function(...)
    return render_to(...)
  end, function_attr)
else
  function render_children(buf, children, raw_text, path)
    for i = 1, #children do
      local child = children[i]
      if type(child) == 'string' then
        buf[#buf + 1] = raw_text and child or escape(child)
      elseif child ~= false and child ~= true then
        render_to(buf, child, raw_text, slot(path, i, child))
      end
    end
  end
end

-- `owners` are the ids of the components whose root is this element (in
-- `data-midnight` on mounted pages).
local function render_element(buf, node, path, owners)
  local tag, props = node[1], node[2]
  local mark = owners and ' data-midnight="' .. escape(table.concat(owners, ' ')) .. '"' or nil
  if mark then
    for i = 1, #owners do
      rendered[owners[i]].tag = tag
    end
  end
  local done = plain_element and plain_element(buf, node, path, mark)
  if done then
    -- (owners are passed to the first element of a component, so there's
    -- one per buffer, see flatten)
    if mark then marked[buf] = done end
    return
  end

  local vars = props['define:vars']
  if vars ~= nil and tag ~= 'script' then
    error('markup: define:vars only works on a <script> (it\'s on a <' .. tag .. '>)', 0)
  end
  local prelude = vars ~= nil and vars ~= false and define_vars(vars)
  buf[#buf + 1] = '<' .. tag
  if mark then
    buf[#buf + 1] = mark
    marked[buf] = #buf
  end

  -- Sorted, so output is deterministic.
  local keys = sorted_keys(props)
  for k = 1, #keys do
    local key = keys[k]
    local value = props[key]
    if key == 'children' or key == 'key' or (prelude and key == 'define:vars') or value == nil or value == false then
      -- skipped
    elseif type(value) == 'function' then
      buf[#buf + 1] = function_attr(key, value)
    elseif value == true then
      buf[#buf + 1] = ' ' .. key
    else
      if type(value) == 'table' and getmetatable(value) == nil then
        value = key == 'style' and style_value(value) or class_value(value)
      end
      buf[#buf + 1] = ' ' .. key .. '="' .. escape(value) .. '"'
    end
  end

  buf[#buf + 1] = '>'

  if VOID[tag] then
    for _, child in ipairs(node[3]) do
      if child ~= false and child ~= true then
        error('markup: <' .. tag .. '> can\'t have children', 0)
      end
    end
    return
  end

  -- text is rendered here: it doesn't need a path (only components do)
  local children, raw_text = node[3], RAW_TEXT[tag]
  if prelude then
    buf[#buf + 1] = prelude
  end
  if is_json_script(tag, props) then
    local empty = true
    for i = 1, #children do
      local child = children[i]
      if type(child) == 'string' and props.type == 'importmap' then
        buf[#buf + 1] = child -- (JSON text, written in the page)
        empty = false
      elseif child ~= false and child ~= true then
        buf[#buf + 1] = json.json(child)[1]
        empty = false
      end
    end
    if empty then
      -- `{x}` w/ x nil (h keeps nil children as false): null, so
      -- JSON.parse gets JSON
      buf[#buf + 1] = 'null'
    end
    buf[#buf + 1] = '</script>'
    return
  end
  render_children(buf, children, raw_text, path)
  buf[#buf + 1] = '</' .. tag .. '>'
end

-- A render's buffers are strings, and the buffers of child components (at
-- their frame's `children` indices). They're only joined at the end of the
-- render: until then, it isn't known whether the page has actions, and
-- `data-midnight` attributes (see `marked`) are only for pages that do.

-- flatten appends the strings of `buf` (and its child components') to `out`,
-- w/o the `data-midnight` attributes of the buffers in `skip` (if any).
local function flatten(buf, out, skip)
  local n = #out
  local attr = skip and skip[buf]
  for i = 1, #buf do
    local part = buf[i]
    if type(part) == 'table' then
      flatten(part, out, skip)
      n = #out
    elseif i ~= attr then
      n = n + 1
      out[n] = part
    end
  end
  return out
end

-- shell is `buf` w/ the html of child components (at `children` indices)
-- replaced by markers.
local shell = native.shell or function(buf, children)
  for i, id in pairs(children) do
    buf[i] = '<!--' .. id .. '-->'
  end
  local html = table.concat(buf)
  for i, id in pairs(children) do
    buf[i] = rendered[id].own
  end
  return html
end

-- join(buf, skip) returns the html of a buffer, w/o the `data-midnight`
-- attributes of the buffers in `skip` (if any, see flatten).
local join = native.join or function(buf, skip)
  return table.concat(flatten(buf, {}, skip))
end

-- html_of returns a component's html (w/ `data-midnight`, for `dispatch`).
local function html_of(entry)
  return join(entry.own)
end

local NO_CHILDREN = {}

local function render_component(buf, node, raw_text, path, owners)
  local id = path .. ':' .. component_id(node[1])
  local entry = tracked and { parent = frame.id }
  rendered[id] = entry or true

  local render_boundary = boundary.render[node[1]]
  if render_boundary then
    local own, own_frame = {}, { id = id, next_action = 0 }
    if entry then entry.own = own end
    render_boundary(own, own_frame, node[2], raw_text, entry)
    buf[#buf + 1] = own
    if entry then
      entry.children = own_frame.children
      frame.children = frame.children or {}
      frame.children[#buf] = id
    end
    return
  end

  -- (if the component fails, `render` restores these)
  local parent, parent_frame = current, frame
  frame = { id = id, next_action = 0, hook = 0, instances = P.instances }
  current = frame
  local result = node[1](node[2])
  current = parent

  if not entry then
    render_to(buf, result, raw_text, id)
    frame = parent_frame
    return
  end

  local ids = { id }
  if owners then
    for i = 1, #owners do
      ids[i + 1] = owners[i]
    end
  end
  local own = {}
  render_to(own, result, raw_text, id, ids)

  entry.own, entry.children = own, frame.children
  frame = parent_frame

  buf[#buf + 1] = own
  if not frame.children then
    frame.children = {}
  end
  frame.children[#buf] = id
end

function render_to(buf, node, raw_text, path, owners)
  local t = type(node)

  if node == nil or node == false or node == true then
    return
  elseif t == 'string' then
    buf[#buf + 1] = raw_text and node or escape(node)
  elseif t == 'number' then
    buf[#buf + 1] = tostring(node)
  elseif t == 'table' then
    local mt = getmetatable(node)
    if mt == Node and type(node[1]) ~= 'string' then
      render_component(buf, node, raw_text, path, owners)
    elseif mt == Node then
      render_element(buf, node, path, owners)
    elseif mt == Raw or mt == Json then
      buf[#buf + 1] = node[1]
    elseif mt ~= nil and mt.__tostring then
      render_to(buf, tostring(node), raw_text, path)
    else -- list of children (ex. a fragment, or the result of `map`)
      render_children(buf, node, raw_text, path)
    end
  elseif t == 'function' then -- lazy child
    render_to(buf, node(), raw_text, path, owners)
  else
    error('markup: can\'t render a ' .. t, 0)
  end
end

local render_depth, nested_renders = 0, 0

-- start resets what's kept per render, for a new (outermost) one.
local function start()
  P.actions, P.errors, rendered, marked, nested_renders = {}, {}, {}, {}, 0
  libs, lib_seen = {}, {}
end

-- finish returns the html of an outermost render, and keeps what later renders
-- need from it.
local function finish(buf, root_frame, was_tracked)
  local html = join(buf, next(P.actions) == nil and marked or nil)
  for id in pairs(P.instances) do
    if not rendered[id] then
      P.instances[id] = nil
    end
  end
  -- (only `dispatch` compares renders, and only pages w/ actions have one)
  if was_tracked and (dispatching or next(P.actions) ~= nil) then
    for _, entry in pairs(rendered) do
      -- (one that failed, in a nested render that was caught, has no html)
      if entry.own then
        entry.shell = shell(entry.own, entry.children or NO_CHILDREN)
      end
    end
    P.last_render = { instances = rendered, shell = shell(buf, root_frame.children or NO_CHILDREN) }
  else
    P.last_render = nil
  end
  return html
end

-- render_root renders a node w/ a frame of its own, and returns its buffer and
-- frame, and whether it's tracked.
local function render_root(node, root)
  local parent, parent_frame, parent_tracked, parent_inert = current, frame, tracked, inert
  tracked, inert = P.mounted ~= nil, false
  frame = { id = root, next_action = 0 }

  render_depth = render_depth + 1
  local buf = {}
  local ok, err = pcall(render_to, buf, node, false, root)
  render_depth = render_depth - 1
  local root_frame, was_tracked = frame, tracked
  current, frame, tracked, inert = parent, parent_frame, parent_tracked, parent_inert
  if not ok then
    error(err, 0)
  end
  return buf, root_frame, was_tracked
end

-- render(node) renders a node (or string, list, etc.) to an HTML string.
function M.render(node)
  -- renders can nest (ex. `tostring(<b/>)` in a component), only the
  -- outermost one starts / finishes a render
  local outermost = render_depth == 0
  if outermost and fragments then
    return with_page(new_page(), false, M.render, node)
  end
  local root = 'r'
  if outermost then
    start()
  else
    nested_renders = nested_renders + 1
    root = 'n' .. nested_renders
  end
  local buf, root_frame, was_tracked = boundary.without_stream(render_root, node, root)
  if outermost then
    return finish(buf, root_frame, was_tracked)
  end
  -- a nested render can't know yet whether the page has actions, so it
  -- keeps the attributes
  return join(buf)
end

-- errors() returns the errors that <Errored>s handled in the last render of the
-- page (messages), for hosts to log. A page w/ any shouldn't be cached.
function M.errors()
  return P.errors
end

-- state(init) returns the state of the component being rendered: a table
-- that's kept between renders (ex. after actions on a mounted page). `init`
-- (a table, or a function returning one) is only used the first time. A
-- component can have several (they're kept by call order, so don't call
-- `state` conditionally).
--
--   local Counter = () -> {
--     local s = state({ count = 0 })
--     return <button onclick={() -> { s.count += 1 }}>{s.count}</button>
--   }
function M.state(init)
  if not current then
    error('markup: state must be called while rendering a component', 2)
  end
  current.hook = current.hook + 1
  local instance = current.instances[current.id]
  if not instance then
    instance = { hooks = {} }
    current.instances[current.id] = instance
  end
  local hooks = instance.hooks
  local value = hooks[current.hook]
  if value == nil then
    if type(init) == 'function' then
      init = init()
    end
    value = init == nil and {} or init
    if type(value) ~= 'table' then
      error('markup: state must be a table (got ' .. type(value) .. ')', 2)
    end
    hooks[current.hook] = value
  end
  return value
end

-- Custom elements: `elements(src, tags)` returns components for the custom
-- elements of a js module (a library), by name. They render their tag (w/
-- their props as attributes, and their children), and a page that uses any of
-- them loads the library once (`document` adds a module script to the <head>,
-- `scripts()` returns them), which registers all of its elements:
--
--   local { CopyButton } = elements('/static/elements.js', { CopyButton = 'got-copy' })
--   <CopyButton src={url}><button>copy</button></CopyButton>
--
-- The module exports each element's class under its name. A class w/ a static
-- `register(tag)` is registered w/ it, others w/ `customElements.define`.
-- Tags are valid custom element names (lowercase, w/ a `-`).
local REGISTER = "const r = (t, n) => { const C = m[n]; " ..
  "if (!C) throw new Error('elements: ' + n + ' (' + t + ') is not exported by ' + src); " ..
  "C.register ? C.register(t) : customElements.get(t) || customElements.define(t, C) };"

function M.elements(src, tags)
  assert(type(src) == 'string', 'markup: elements requires the url of a js module')
  assert(type(tags) == 'table', 'markup: elements requires a table of tags, by name')
  local lib = { src = src, tags = {} }
  local components = {}
  for _, name in ipairs(sorted_keys(tags)) do
    local tag = tags[name]
    if type(tag) ~= 'string' or not tag:match('^%l[%l%d._%-]*%-[%l%d._%-]*$') then
      error('markup: elements: ' .. tostring(name) .. ' = ' .. tostring(tag) ..
        ' is not a custom element name (lowercase, w/ a -)', 2)
    end
    lib.tags[#lib.tags + 1] = { name, tag }
    components[name] = function(props)
      if not lib_seen[lib] then
        lib_seen[lib] = true
        libs[#libs + 1] = lib
      end
      local attrs = {}
      for k, v in pairs(props) do
        if k ~= 'children' then
          attrs[k] = v
        end
      end
      return setmetatable({ tag, attrs, props.children or {} }, Node)
    end
  end
  return components
end

-- scripts_from returns the module scripts of the libraries used in the last
-- render, from the `first`th one.
local function scripts_from(first)
  local out = {}
  for l = first, #libs do
    local lib = libs[l]
    local calls = {}
    for i, t in ipairs(lib.tags) do
      calls[i] = 'r(' .. js_string(t[2]) .. ', ' .. js_string(t[1]) .. ');'
    end
    out[#out + 1] = '<script type="module">import * as m from ' .. js_string(lib.src) ..
      '; const src = ' .. js_string(lib.src) .. '; ' .. REGISTER .. ' ' .. table.concat(calls, ' ') .. '</script>'
  end
  return table.concat(out)
end

-- scripts() returns the module scripts that load the element libraries used
-- in the last render (or '' if none).
function M.scripts()
  return scripts_from(1)
end

-- mount(root, { rpc, headers, morph }) renders `root()` as the page, and
-- makes functions in `on*` attributes work: they're registered as actions,
-- and clicking (etc.) POSTs `{ id, data }` (json) to the `rpc` url (or w/o
-- one, to the page's own url, as the browser sees it), which should respond
-- w/ `dispatch(id, data)` (what changed on the page).
-- `headers` are sent along (ex. to find this page's state on the server). A
-- 410 (gone) response reloads the page. `morph` is how updates are applied:
-- by default w/ idiomorph (inlined in the page, see `vendored_morph` in
-- markup/client.lua), a url
-- to load it from instead, or false to swap elements (loses focus, etc.).
--
-- The host has to keep this lua state alive between the page and its actions
-- (ex. a rest `page` handler, which does all of this for you).
function M.mount(root, opts)
  opts = opts or {}
  assert(type(root) == 'function', 'markup: mount requires a function')
  assert(opts.rpc == nil or type(opts.rpc) == 'string', 'markup: mount: rpc must be a url (a string)')
  local morph = opts.morph
  if morph == nil then
    morph = client.vendored_morph()
  elseif type(morph) == 'string' then
    morph = { src = morph }
  end
  P.mounted = { root = root, rpc = opts.rpc, headers = opts.headers or {}, morph = morph }
  return root()
end

-- Root elements that can't be replaced on their own (or be in a <template>).
local DOCUMENT_TAGS = { html = true, head = true, body = true }

-- last_index returns where the last `needle` is in `s` (a plain search, which is
-- much faster than a pattern anchored at the end).
local function last_index(s, needle)
  local last
  local i = s:find(needle, 1, true)
  while i do
    last = i
    i = s:find(needle, i + 1, true)
  end
  return last
end

-- A component's html is only needed to send what changed in a response,
-- comparing renders only needs their shells. So once a response is made, its
-- buffer is dropped.
local function forget_html()
  if P.last_render then
    for _, entry in pairs(P.last_render.instances) do
      entry.own, entry.children = nil, nil
    end
  end
end

-- changed returns the components that changed between two renders, as
-- `<template data-midnight-target="id">html</template>`s, or nil if the whole
-- page has to be sent.
local function changed(before, after)
  if before.shell ~= after.shell then
    return nil -- something outside of any component
  end

  local targets = {}
  for id, entry in pairs(after.instances) do
    local previous = before.instances[id]
    -- (new / removed components change their parent's shell)
    if id:sub(1, 1) == 'r' and previous and previous.shell ~= entry.shell then
      -- w/o a root element of its own, it's replaced w/ its parent
      local target = id
      while target ~= 'r' and not after.instances[target].tag do
        target = after.instances[target].parent
      end
      if target == 'r' or DOCUMENT_TAGS[after.instances[target].tag] then
        return nil
      end
      targets[target] = true
    end
  end

  -- components replaced w/ a parent don't need to be sent on their own
  local ids = {}
  for id in pairs(targets) do
    local parent, covered = after.instances[id].parent, false
    while parent ~= 'r' and not covered do
      covered = targets[parent] or false
      parent = after.instances[parent].parent
    end
    if not covered then
      ids[#ids + 1] = id
    end
  end
  table.sort(ids)

  local out = {}
  for _, id in ipairs(ids) do
    out[#out + 1] = '<template data-midnight-target="' .. escape(id) .. '">' .. html_of(after.instances[id]) .. '</template>'
  end
  return table.concat(out)
end

-- dispatch(id, data) runs an action w/ the event `data` sent by the client,
-- and returns what changed on the page as a response table ({ headers, body },
-- ex. for a rest handler): the components that changed (their html, by id),
-- or the whole page when something outside of a component (with its own root
-- element) changed. Nothing changed is an empty body.
function M.dispatch(id, data)
  assert(P.mounted, 'markup: dispatch requires a mounted page (see mount)')
  local headers = { ['Content-Type'] = 'text/html; charset=utf-8' }
  local action = P.actions[id]
  if not action then
    -- a stale action, ex. a second click on a button the first one removed:
    -- the client is out of date, so it gets the whole page
    return { headers = headers, body = M.document(detached(P.mounted.root)) }
  end

  local before, sent = P.last_render, P.sent_sheets
  dispatching = true
  local ok, page = pcall(function()
    detached(action, data or {})
    return M.document(detached(P.mounted.root))
  end)
  dispatching = false
  if not ok then
    error(page, 0)
  end

  -- new styles (from `css` calls the page hasn't seen) need the whole page
  local body = before and #sheets == sent and changed(before, P.last_render) or page
  forget_html()
  return { headers = headers, body = body }
end

-- is_interactive returns whether the last render of a mounted page had any
-- actions (if not, the page is static: it never calls the server back, so
-- there's nothing to keep around for it).
function M.is_interactive()
  return P.mounted ~= nil and next(P.actions) ~= nil
end

-- session() is a page of its own: its own components' state and actions, so
-- one lua state can serve many pages at once (ex. a panel for each viewer),
-- instead of the one `mount` makes. Its actions are rendered as
-- `data-mn-<event>="id"` attributes (ex. `data-mn-click`), w/o a client
-- script: the host finds them, summarizes the event (like `mount`'s client:
-- `{ type, value, checked, key, form }`), and calls `dispatch`.
--
--   local s = session()
--   local html = s:render(() -> <App/>)  -- (again after each action)
--   s:dispatch(id, data)                  -- runs the action, false if stale
local Session = {}
Session.__index = Session

function M.session()
  return setmetatable({ page = new_page() }, Session)
end

-- render(root) renders `root()` (or `root`, a node) w/ this session's state,
-- and keeps it as the page's root.
function Session:render(root)
  if type(root) ~= 'function' then
    local node = root
    root = function() return node end
  end
  local page = self.page
  page.mounted = { root = root, attrs = 'data' }
  return with_page(page, false, function() return M.render(detached(root)) end)
end

-- rerender() renders the root of the last `render` again.
function Session:rerender()
  assert(self.page.mounted, 'markup: rerender requires a rendered session')
  return self:render(self.page.mounted.root)
end

-- dispatch(id, data) runs the action `id` (from the last render) w/ the
-- event `data`. Returns false if there's no such action (ex. the client is
-- out of date). Render again for what changed.
function Session:dispatch(id, data)
  local action = self.page.actions[id]
  if not action then
    return false
  end
  action(data or {})
  return true
end

-- is_interactive returns whether the last render had any actions.
function Session:is_interactive()
  return next(self.page.actions) ~= nil
end

-- compose makes a document of a page's html: w/ a doctype, its styles, and
-- scripts.
local function compose(html)
  -- where the styles go
  local styles, styles_at = M.styles() .. M.scripts(), 1
  if styles ~= '' then
    local _, html_start = html:find('^%s*<html[^>]*>')
    styles_at = html:find('</head>', 1, true)
    if not styles_at and html_start then -- <html> w/o a <head>
      styles, styles_at = '<head>' .. styles .. '</head>', html_start + 1
    end
    styles_at = styles_at or 1
  end
  if P.mounted then
    P.sent_sheets = #sheets
    if not dispatching then
      forget_html()
    end
  end
  -- (pages can be big: they're put together once)
  if not M.is_interactive() then
    return table.concat({ '<!DOCTYPE html>', html:sub(1, styles_at - 1), styles, html:sub(styles_at) })
  end

  local headers = {}
  for _, key in ipairs(sorted_keys(P.mounted.headers)) do
    headers[#headers + 1] = js_string(key) .. ': ' .. js_string(P.mounted.headers[key])
  end
  local rpc = P.mounted.rpc and js_string(P.mounted.rpc) or 'null'
  local cfg = '{ rpc: ' .. rpc .. ', headers: { ' .. table.concat(headers, ', ') .. ' } }'
  local script = '<script>' .. client.CLIENT:format(cfg) .. '</script>'
  if P.mounted.morph and P.mounted.morph.src then
    script = '<script src="' .. escape(P.mounted.morph.src) .. '"></script>' .. script
  elseif P.mounted.morph then
    script = '<script>' .. P.mounted.morph.inline .. '</script>' .. script
  end
  local script_at = last_index(html, '</body>') or last_index(html, '</html>') or #html + 1
  local first, first_at, second, second_at = styles, styles_at, script, script_at
  if script_at < styles_at then
    first, first_at, second, second_at = script, script_at, styles, styles_at
  end
  return table.concat({
    '<!DOCTYPE html>', html:sub(1, first_at - 1), first,
    html:sub(first_at, second_at - 1), second, html:sub(second_at),
  })
end

-- document(node) is like render, but prefixed w/ `<!DOCTYPE html>`. For a
-- mounted page w/ actions, it includes the client script.
function M.document(node)
  if fragments and render_depth == 0 then
    return with_page(new_page(), false, M.document, node)
  end
  return compose(M.render(node))
end

-- with_frame calls `render_to` w/ this frame.
local function with_frame(buf, own_frame, node, raw_text, path, is_inert)
  local parent, parent_inert = frame, inert
  frame, inert = own_frame, inert or is_inert or false
  render_to(buf, node, raw_text, path)
  frame, inert = parent, parent_inert
end

-- What <Errored>, <Loading>, and streaming use of the render.
boundary = require('midnight.markup.boundary')({
  page = function() return P end,
  rendered = function() return rendered end,
  marked = function() return marked end,
  inert = function() return inert end,
  -- render(buf, frame, node, raw_text, path, inert) renders a node into `buf`
  render = with_frame,
  -- try is render, but returns false and the error if it fails
  try = function(...)
    local parent, parent_frame, parent_tracked, parent_inert = current, frame, tracked, inert
    local ok, err = pcall(with_frame, ...)
    current, frame, tracked, inert = parent, parent_frame, parent_tracked, parent_inert
    return ok, err
  end,
  -- nested calls `fn` as part of the page's render, after its first part
  nested = function(fn, ...)
    local parent_tracked = tracked
    tracked = P.mounted ~= nil
    render_depth = render_depth + 1
    local ok, err = pcall(fn, ...)
    render_depth = render_depth - 1
    tracked = parent_tracked
    if not ok then
      error(err, 0)
    end
  end,
  finish = finish,
  compose = compose,
  scripts = scripts_from,
  script_count = function() return #libs end,
})
M.Errored, M.Loading = boundary.Errored, boundary.Loading

-- stream(node) starts rendering the mounted page, w/o what's in its <Loading>s.
-- For hosts that can send a page in parts (see markup/boundary.lua, and
-- pages/stream.go):
--
--   local s = stream(node)
--   local first = s:shell()       -- the page, w/ fallbacks
--   while s:has_pending() do
--     s:step()                    -- renders the next <Loading>
--     send(s:chunks())            -- html to add to the page
--   end
--   s:document()                  -- the whole page (ex. to cache)
--
-- A page w/ actions (`is_interactive`) can't be sent in parts.
function M.stream(node)
  assert(P.mounted, 'markup: stream requires a mounted page (see mount)')
  return boundary.start(function()
    start()
    return render_root(node, 'r')
  end)
end

Node.__tostring = M.render

return M
