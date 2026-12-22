-- midnight.markup.css: scoped styles. Part of midnight.markup, which has the
-- public functions.

local sorted_keys = require('midnight.markup.node').sorted_keys

local M = {}

-- Scoped styles. `css(rules)` turns lua tables into css, w/ class names
-- generated from a hash of the rules (so they're the same everywhere the rules
-- are), and returns them by name:
--
--   local s = css({
--     card = {
--       padding = '1rem',
--       backgroundColor = '#222',        -- (or background_color)
--       ['&:hover'] = { borderColor = 'gold' }, -- `&` is the class
--       ['$title'] = { margin = 0 },     -- `$name` is another class here
--       ['img'] = { width = '100%' },    -- descendants
--       ['@media (max-width: 600px)'] = { padding = '.5rem' },
--     },
--     title = { color = 'gold' },
--   })
--   <section class={s.card}><h2 class={s.title}>hi</h2></section>
--
-- `document` includes all the styles (in a <style> in the <head>, which is
-- added to an <html> w/o one, or at the start), and `styles()` returns them, to put them somewhere else (ex. in a
-- shadow root).

local sheets = {} -- css text of each `css` call (in order, no duplicates)
local sheet_hashes = {}

local BASE36 = '0123456789abcdefghijklmnopqrstuvwxyz'
local function hash(s)
  local h = 5381
  for i = 1, #s do
    h = (h * 33 + s:byte(i)) % 4294967296
  end
  local out = ''
  repeat
    local digit = h % 36
    out = BASE36:sub(digit + 1, digit + 1) .. out
    h = (h - digit) / 36
  until h == 0
  return out
end

-- fontSize / font_size -> font-size
local function property(name)
  return (name:gsub('_', '-'):gsub('(%l)(%u)', function(a, b)
    return a .. '-' .. b:lower()
  end))
end

-- Generated class names end w/ HASH until the hash (of the css w/ them) is
-- known. (Not \0, lua 5.1 patterns can't have it.)
local HASH = '\1'

local function css_rule(selector, rules, out)
  local declarations, nested = {}, {}
  for _, key in ipairs(sorted_keys(rules)) do
    local value = rules[key]
    if type(value) == 'table' then
      nested[#nested + 1] = key
    else
      declarations[#declarations + 1] = property(key) .. ': ' .. tostring(value) .. ';'
    end
  end
  if #declarations > 0 then
    out[#out + 1] = selector .. ' { ' .. table.concat(declarations, ' ') .. ' }'
  end

  for _, key in ipairs(nested) do
    local refs = key:gsub('%$([%w_]+)', '.%1-' .. HASH)
    if key:sub(1, 1) == '@' then
      local inner = {}
      css_rule(selector, rules[key], inner)
      out[#out + 1] = key .. ' { ' .. table.concat(inner, ' ') .. ' }'
    elseif refs:find('&', 1, true) then
      css_rule((refs:gsub('&', function() return selector end)), rules[key], out)
    else
      css_rule(selector .. ' ' .. refs, rules[key], out)
    end
  end
end

-- A top-level `@` key is an at-rule of its own, not a class: its keys are
-- the rule's own selectors, as written (`from`, `50%`, ...), ex.
-- `['@keyframes float'] = { from = { opacity = 0 }, to = { opacity = 1 } }`.
-- Its name isn't hashed, so pick one that won't collide.
local function is_at_rule(name)
  return name:sub(1, 1) == '@'
end

function M.css(rules)
  assert(type(rules) == 'table', 'markup: css requires a table of rules, by class name')
  local out = {}
  for _, name in ipairs(sorted_keys(rules)) do
    assert(type(rules[name]) == 'table', 'markup: css rules for ' .. name .. ' must be a table')
    if is_at_rule(name) then
      local inner = {}
      for _, selector in ipairs(sorted_keys(rules[name])) do
        css_rule(selector, rules[name][selector], inner)
      end
      out[#out + 1] = name .. ' { ' .. table.concat(inner, ' ') .. ' }'
    else
      css_rule('.' .. name .. '-' .. HASH, rules[name], out)
    end
  end
  local text = table.concat(out, '\n')
  local h = hash(text)

  if not sheet_hashes[h] then
    sheet_hashes[h] = true
    sheets[#sheets + 1] = (text:gsub(HASH, h))
  end

  local names = {}
  for _, name in ipairs(sorted_keys(rules)) do
    if not is_at_rule(name) then
      names[name] = name .. '-' .. h
    end
  end
  return names
end

-- styles() returns all the styles from `css`, as a <style> (or '' if none).
function M.styles()
  if #sheets == 0 then
    return ''
  end
  return '<style data-midnight-css>\n' .. table.concat(sheets, '\n') .. '\n</style>'
end

-- for the rest of midnight.markup (`dispatch` sends the page when there are
-- new ones)
M.sheets = sheets

return M
