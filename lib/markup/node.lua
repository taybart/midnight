-- midnight.markup.node: elements and trusted html (what `h` and `raw` build),
-- and the helpers for them. Part of midnight.markup, which has the public
-- functions.

local M = {}

-- metatable of elements: { tag, props, children } (an element), or
-- { component, props } (a component, w/ its children in props.children).
-- Arrays, not { tag = ..., ... }: a table w/ string keys costs a lot more.
local Node = {}
local Raw = {} -- metatable of trusted HTML

local ESCAPES = {
  ['&'] = '&amp;', ['<'] = '&lt;', ['>'] = '&gt;', ['"'] = '&quot;', ["'"] = '&#39;',
}

local find, gsub = string.find, string.gsub

local function escape(s)
  if type(s) ~= 'string' then s = tostring(s) end
  -- most text has nothing to escape: find is cheaper than gsub's copy
  if not find(s, '[&<>"\']') then return s end
  return (gsub(s, '[&<>"\']', ESCAPES))
end

local function is_callable(v)
  if type(v) == 'function' then return true end
  local mt = getmetatable(v)
  return type(mt) == 'table' and mt.__call ~= nil
end

-- h(tag, props, ...children)
--   tag: string (element), function (component), or nil (fragment)
--
-- Components aren't called here, but when they're rendered (top down, see
-- render_component), w/ their props (`props.children` holds the children).
-- `nil`, `false`, and `true` children render nothing, so `{cond && <b/>}`
-- works as expected. They're kept (nil as false) as placeholders, so a
-- condition doesn't change the position (and so the state) of the children
-- after it.
function M.h(tag, props, ...)
  local children = { ... }
  for i = 1, select('#', ...) do
    if children[i] == nil then
      children[i] = false
    end
  end

  if tag == nil then
    -- fragments are h(nil, nil, ...): props mean a component that's nil
    if props ~= nil then
      error('markup: component is nil (not defined, or not imported?)', 2)
    end
    return children
  elseif type(tag) == 'string' then
    return setmetatable({ tag, props or {}, children }, Node)
  elseif is_callable(tag) then
    props = props or {}
    props.children = children
    return setmetatable({ tag, props }, Node)
  end

  error('markup: invalid element type (' .. type(tag) .. ')', 2)
end

-- raw(html) marks a string as trusted HTML, which is rendered as is.
function M.raw(html)
  return setmetatable({ tostring(html) }, Raw)
end

-- is_element(v) returns whether `v` was built by `h` (an element or a
-- component).
function M.is_element(v)
  return getmetatable(v) == Node
end

-- map(list, fn) returns a list of `fn(value, index)` (for rendering lists:
-- `{map(items, item -> <li>{item}</li>)}`).
function M.map(list, fn)
  local out = {}
  for i, value in ipairs(list) do
    out[#out + 1] = fn(value, i)
  end
  return out
end

local NO_KEYS = {}

-- (callers only read the keys, so tables w/o any share NO_KEYS)
local function sorted_keys(t)
  if next(t) == nil then return NO_KEYS end
  local keys, n = {}, 0
  for key in pairs(t) do
    if type(key) == 'string' then n = n + 1; keys[n] = key end
  end
  if n > 1 then table.sort(keys) end
  return keys
end

-- <Meta title="..." description="..." url="..." image="..."/> is the <head>
-- boilerplate: charset, viewport, <title>, description, canonical link, and
-- the Open Graph / twitter card tags. Props left out are left out (charset and
-- viewport are always there, `viewport={false}` drops it). Children go after.
--
--   title, description, url (canonical + og:url), image, image_alt,
--   site_name, type ('website'), twitter ('@handle'), theme_color, icon,
--   viewport ('width=device-width, initial-scale=1')
function M.Meta(props)
  local h = M.h
  local function meta(key, name, content)
    if content == nil or content == false then return false end
    return h('meta', { [key] = name, content = content })
  end
  local viewport = props.viewport
  if viewport == nil then viewport = 'width=device-width, initial-scale=1' end
  return {
    h('meta', { charset = 'utf-8' }),
    meta('name', 'viewport', viewport),
    props.title and h('title', nil, props.title) or false,
    meta('name', 'description', props.description),
    props.url and h('link', { rel = 'canonical', href = props.url }) or false,
    props.icon and h('link', { rel = 'icon', href = props.icon }) or false,
    meta('name', 'theme-color', props.theme_color),
    meta('property', 'og:type', props.type or 'website'),
    meta('property', 'og:site_name', props.site_name),
    meta('property', 'og:title', props.title),
    meta('property', 'og:description', props.description),
    meta('property', 'og:url', props.url),
    meta('property', 'og:image', props.image),
    meta('property', 'og:image:alt', props.image and props.image_alt),
    meta('name', 'twitter:card', props.image and 'summary_large_image' or 'summary'),
    meta('name', 'twitter:site', props.twitter),
    props.children or false,
  }
end

-- `style={{ color = 'red', ['font-size'] = '2em' }}`
local function style_value(style)
  local parts = {}
  for _, key in ipairs(sorted_keys(style)) do
    parts[#parts + 1] = key .. ': ' .. tostring(style[key])
  end
  return table.concat(parts, '; ')
end

-- cx(...) joins class names: strings and numbers are kept, `false` / `nil`
-- are dropped, and a table is flattened (array entries, then truthy string
-- keys), so conditional and nested classes compose:
--
--   class={cx('btn', active && 'on', { 'a', 'b' })}
--   class={{ 'btn', 'btn-lg', active = isActive }}   -- the class attribute's own table form
local function append_class(parts, v)
  if v == nil or v == false then
    return
  end
  local t = type(v)
  if t == 'string' or t == 'number' then
    parts[#parts + 1] = tostring(v)
  elseif t == 'table' and getmetatable(v) == nil then
    for _, name in ipairs(v) do
      append_class(parts, name)
    end
    for _, key in ipairs(sorted_keys(v)) do
      if v[key] then parts[#parts + 1] = key end
    end
  end
end

function M.cx(...)
  local parts = {}
  for i = 1, select('#', ...) do
    append_class(parts, (select(i, ...)))
  end
  return table.concat(parts, ' ')
end

-- `class={{ 'btn', 'btn-lg', active = isActive }}`
local function class_value(class)
  return M.cx(class)
end

-- js string literal (single quoted), safe in html attributes and <script>
local function js_string(s)
  return "'" .. tostring(s):gsub('[%c\'"\\<>&]', function(c)
    return string.format('\\u%04x', c:byte())
  end) .. "'"
end

Raw.__tostring = function(self) return self[1] end

-- for the rest of midnight.markup
M.Node = Node -- (its __tostring is `render`, see markup.lua)
M.Raw = Raw
M.escape = escape
M.sorted_keys = sorted_keys
M.style_value = style_value
M.class_value = class_value
M.js_string = js_string

return M
