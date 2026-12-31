-- Runs the snippets of cases.txt, see its first lines.
--
--   luajit testdata/lua/run.lua testdata/lua/cases.txt > new.txt
--
-- writes the file again with LuaJIT's answers. The Go test (TestLuaCases) loads this
-- too, and compares Midnight's answers to the ones in the file.

local function quote(c) return ('\\%d'):format(c:byte()) end

local function value(v)
  if type(v) == 'string' then return '"' .. v:gsub('[^\32-\126]', quote) .. '"' end
  if type(v) == 'number' or type(v) == 'boolean' or v == nil then return tostring(v) end
  return '<' .. type(v) .. '>'
end

local function list(...)
  local out = {}
  for i = 1, select('#', ...) do out[i] = value((select(i, ...))) end
  return table.concat(out, ', ')
end

-- the answer is what the snippet returns, after a line for each show(...)
local function run(code)
  local f, err = loadstring('return ' .. code, '=case')
  if not f then f, err = loadstring(code, '=case') end
  if not f then return 'syntax error' end
  local shown = {}
  local env = setmetatable({ show = function(...) shown[#shown + 1] = list(...) end }, { __index = _G })
  for k, v in pairs(coroutine) do env[k] = v end
  local function finish(ok, ...)
    if not ok then shown[#shown + 1] = 'error'
    elseif select('#', ...) > 0 or #shown == 0 then shown[#shown + 1] = list(...) end
  end
  finish(pcall(setfenv(f, env)))
  return table.concat(shown, ' | ')
end

local path, load_only = ...
if load_only then return run end

local code = {}
for line in io.lines(path) do
  if line:find('^%-%->') then
    print('--> ' .. run(table.concat(code, '\n')))
  else
    print(line)
    if line == '' then code = {} elseif not line:find('^%-%-') then code[#code + 1] = line end
  end
end
