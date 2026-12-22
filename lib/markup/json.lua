-- midnight.markup.json: JSON data for the page's own js. Part of
-- midnight.markup, which has the public functions.

local node = require('midnight.markup.node')
local Node, Raw = node.Node, node.Raw
local find, gsub = string.find, string.gsub

local M = {}

-- JSON data (for the page's own js) ----------------------------------------
--
-- A `<script type="application/json">`'s children are encoded as JSON when
-- it's rendered, so a page can hand data to its js:
--
--   <script type="application/json" id="repos">{repos}</script>
--   <Data id="repos" value={repos}/>                 -- the same
--   JSON.parse(document.getElementById('repos').textContent)
--
-- The JSON never has a `<`, `>`, or `&` (they're \u escaped), so nothing in
-- the data can close the <script>. json(v) / json_text(s) values are already
-- encoded, and pass through as is.

local Json = {} -- metatable of encoded JSON (safe in a <script>)

-- array(t) / object(t) mark how a table is encoded when that can't be told
-- from its keys: an empty table could be either, and is an error unmarked.
local shapes = setmetatable({}, { __mode = 'k' })
function M.array(t) t = t or {}; shapes[t] = 'array'; return t end
function M.object(t) t = t or {}; shapes[t] = 'object'; return t end

local JSON_ESCAPES = {
  ['"'] = '\\"', ['\\'] = '\\\\', ['\b'] = '\\b', ['\f'] = '\\f',
  ['\n'] = '\\n', ['\r'] = '\\r', ['\t'] = '\\t',
  ['<'] = '\\u003c', ['>'] = '\\u003e', ['&'] = '\\u0026',
}
local function json_escape(c)
  return JSON_ESCAPES[c] or string.format('\\u%04x', c:byte())
end

local function json_string(s)
  if find(s, '[%c"\\<>&\226]') then
    s = gsub(s, '[%c"\\<>&]', json_escape)
    -- valid JSON, but line terminators in js before ES2019
    s = gsub(gsub(s, '\226\128\168', '\\u2028'), '\226\128\169', '\\u2029')
  end
  return '"' .. s .. '"'
end

local encode_json

local function json_table(t, out, path, seen)
  local mt = getmetatable(t)
  if mt == Json then
    out[#out + 1] = t[1]
    return
  elseif mt == Node or mt == Raw then
    error('markup: json: can\'t encode an element' .. path, 0)
  end
  if seen[t] then
    error('markup: json: cycle' .. path, 0)
  end
  seen[t] = true

  local n, count, strings = #t, 0, true
  for k in pairs(t) do
    count = count + 1
    if type(k) ~= 'string' then strings = false end
  end
  local shape = shapes[t]
  if not shape then
    if count == 0 then
      error('markup: json: empty table' .. path .. ' could be [] or {}: use array(t) or object(t)', 0)
    elseif count == n then
      shape = 'array'
    elseif strings then
      shape = 'object'
    else
      error('markup: json: table' .. path .. ' has keys that aren\'t 1..n or all strings', 0)
    end
  end

  if shape == 'array' then
    if count ~= n then
      error('markup: json: array' .. path .. ' isn\'t a sequence', 0)
    end
    out[#out + 1] = '['
    for i = 1, n do
      if i > 1 then out[#out + 1] = ',' end
      encode_json(t[i], out, path .. '[' .. i .. ']', seen)
    end
    out[#out + 1] = ']'
  else
    if not strings then
      error('markup: json: object' .. path .. ' has non-string keys', 0)
    end
    local keys = {}
    for k in pairs(t) do keys[#keys + 1] = k end
    table.sort(keys) -- deterministic output
    out[#out + 1] = '{'
    for i, k in ipairs(keys) do
      if i > 1 then out[#out + 1] = ',' end
      out[#out + 1] = json_string(k)
      out[#out + 1] = ':'
      encode_json(t[k], out, path .. '.' .. k, seen)
    end
    out[#out + 1] = '}'
  end
  seen[t] = nil
end

function encode_json(v, out, path, seen)
  local t = type(v)
  if v == nil then
    out[#out + 1] = 'null'
  elseif t == 'boolean' then
    out[#out + 1] = v and 'true' or 'false'
  elseif t == 'number' then
    if v ~= v or v == math.huge or v == -math.huge then
      error('markup: json: ' .. tostring(v) .. path .. ' isn\'t a JSON number', 0)
    end
    if v == math.floor(v) and v > -2^53 and v < 2^53 then
      out[#out + 1] = string.format('%d', v)
    else
      local short = string.format('%.14g', v)
      out[#out + 1] = tonumber(short) == v and short or string.format('%.17g', v)
    end
  elseif t == 'string' then
    out[#out + 1] = json_string(v)
  elseif t == 'table' then
    json_table(v, out, path, seen)
  else
    error('markup: json: can\'t encode a ' .. t .. path, 0)
  end
end

-- json(v) encodes a value as JSON (see above), for a JSON <script>.
function M.json(v)
  if getmetatable(v) == Json then return v end
  local out = {}
  encode_json(v, out, '', {})
  return setmetatable({ table.concat(out) }, Json)
end

-- json_text(s) is JSON encoded by the host (ex. Go's encoding/json), trusted to
-- be valid and to have no `<` (like raw, it's rendered as is).
function M.json_text(s)
  return setmetatable({ tostring(s) }, Json)
end

-- <Data id="x" value={v}/> is <script type="application/json" id="x">{v}</script>.
function M.Data(props)
  return node.h('script', { type = 'application/json', id = props.id }, M.json(props.value))
end

-- <script define:vars={{ name = value }}> declares each name in the script, as if
-- it started w/ `const name = <value>;`:
--
--   <script define:vars={{ repos = props.repos }}>
--     const hits = repos.filter(r => r.name.includes(q))
--   </script>
--
-- Values are encoded like json(v) and parsed in the browser
-- (JSON.parse('...'), which is faster than a js literal for big data, and
-- has no `__proto__` surprises). The JSON has no `<`, and is in a js string,
-- so nothing in the data can close the <script>.
local JS_RESERVED = {}
for word in ([[break case catch class const continue debugger default delete do
  else enum export extends false finally for function if import in instanceof
  new null return super switch this throw true try typeof var void while with
  yield let static implements interface package private protected public
  await arguments eval undefined NaN Infinity]]):gmatch('%S+') do
  JS_RESERVED[word] = true
end

local function define_vars(data)
  if type(data) ~= 'table' or getmetatable(data) ~= nil then
    error('markup: <script define:vars={...}> takes a table of names to values', 0)
  end
  local names = {}
  for name in pairs(data) do
    if type(name) ~= 'string' or not find(name, '^[%a_$][%w_$]*$') or JS_RESERVED[name] then
      error('markup: <script define:vars={...}>: ' .. tostring(name) .. ' isn\'t a js variable name', 0)
    end
    names[#names + 1] = name
  end
  table.sort(names)
  local out = {}
  for _, name in ipairs(names) do
    local ok, encoded = pcall(M.json, data[name])
    if not ok then
      error((gsub(encoded, '^markup: json: ', 'markup: <script define:vars={...}>: ' .. name .. ': ')), 0)
    end
    -- in a '...' js string, JSON only needs \ and ' escaped (it has no
    -- line terminators or `<`)
    local js = gsub(gsub(encoded[1], '\\', '\\\\'), "'", "\\'")
    out[#out + 1] = 'const ' .. name .. " = JSON.parse('" .. js .. "');\n"
  end
  return table.concat(out)
end

-- (an import map's JSON too: `{{ imports = { ... } }}` is encoded, and one
-- written as JSON text passes through as is)
local function is_json_script(tag, props)
  return tag == 'script' and (props.type == 'application/json' or props.type == 'importmap')
end

Json.__tostring = function(self) return self[1] end

-- for the rest of midnight.markup
M.Json = Json
M.define_vars = define_vars
M.is_json_script = is_json_script

return M
