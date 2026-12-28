-- midnight.markup.boundary: <Errored> and <Loading>, and streaming pages with
-- them. Part of midnight.markup, which gives it what it needs from the render
-- (`core`, see there).
--
-- <Errored fallback={...}> renders its children, or `fallback` if they fail: an
-- element, or a function of the error that returns one.
--
-- <Loading fallback={...}> renders its children. While a page is streamed (see
-- `stream`), they're rendered after the rest of the page, which can be sent with
-- `fallback` in their place. Any other render waits for them.

local css = require('midnight.markup.css')
local client = require('midnight.markup.client')

return function(core)
  local B = {}

  -- Both have a buffer (`own`) and a frame (`f`) of their own, like
  -- components do, so their html can be replaced.

  -- The page being streamed: { pending = {}, regions = {}, queue = {} }
  -- pending: the <Loading>s that are left to render, in order
  -- regions: by buffer, what can change after the page is sent. It's between
  --   comments (<!--mn:1--> ... <!--/mn:1-->), not in an element, so it doesn't
  --   affect the layout.
  -- queue: the regions that changed since they were sent (see chunks)
  local stream
  -- The closest <Errored> around what's being rendered: { own, f, props, raw_text, outer }
  local errored

  local function starts_with(s, prefix)
    return s:sub(1, #prefix) == prefix
  end

  -- inside is whether `id` (of a component or action) is in the boundary `f`
  local function inside(id, f)
    return starts_with(id, f.id .. '.') or starts_with(id, f.id .. '#')
  end

  -- clear drops everything that was rendered in a boundary.
  local function clear(own, f)
    for i = #own, 1, -1 do
      own[i] = nil
    end
    f.children, f.next_action = nil, 0
    core.marked()[own] = nil
    local actions, rendered = core.page().actions, core.rendered()
    for id in pairs(actions) do
      if inside(id, f) then actions[id] = nil end
    end
    for id in pairs(rendered) do
      if inside(id, f) then rendered[id] = nil end
    end
    if stream then
      local pending = {}
      for _, p in ipairs(stream.pending) do
        if not inside(p.f.id, f) then pending[#pending + 1] = p end
      end
      stream.pending = pending
    end
  end

  local function add_region(own)
    if not stream then return nil end
    stream.last = stream.last + 1
    local region = { n = stream.last, own = own }
    stream.regions[own] = region
    return region
  end

  local function enqueue(region)
    region.queued = true
    stream.queue[#stream.queue + 1] = region
  end

  -- fail renders the fallback of an <Errored>.
  local function fail(e, err)
    local errors = core.page().errors
    errors[#errors + 1] = tostring(err)
    clear(e.own, e.f)
    local fallback = e.props.fallback
    if type(fallback) == 'function' then
      fallback = fallback(err)
    end
    errored = e.outer
    local ok, fallback_err = core.try(e.own, e.f, fallback, e.raw_text, e.f.id .. '.f')
    if not ok then
      error(fallback_err, 0)
    end
  end

  function B.Errored() error('markup: <Errored> can only be rendered', 2) end
  function B.Loading() error('markup: <Loading> can only be rendered', 2) end

  local render = {}

  render[B.Errored] = function(own, f, props, raw_text, entry)
    local e = { own = own, f = f, props = props, raw_text = raw_text, entry = entry, outer = errored }
    e.region = add_region(own)
    errored = e
    local ok, err = core.try(own, f, props.children, raw_text, f.id)
    errored = e.outer
    if not ok then
      fail(e, err)
    end
  end

  render[B.Loading] = function(own, f, props, raw_text, entry)
    if core.inert() then
      -- (in another's fallback: that has to be ready now)
      core.render(own, f, props.fallback, raw_text, f.id .. '.f')
    elseif not stream or raw_text then
      core.render(own, f, props.children, raw_text, f.id)
    else
      local p = { own = own, f = f, props = props, entry = entry, errored = errored, fallback = {} }
      -- (it's replaced, so functions in it aren't actions)
      core.render(p.fallback, { id = f.id .. '.f', next_action = 0 }, props.fallback, false, f.id .. '.f', true)
      p.region = add_region(own)
      p.region.pending = p
      stream.pending[#stream.pending + 1] = p
    end
  end

  -- renderers of the boundaries, by component
  B.render = render

  -- without_stream(fn, ...) calls `fn` for a render that isn't part of the
  -- streamed page (ex. `tostring(<b/>)` in a component).
  function B.without_stream(fn, ...)
    local previous, previous_errored = stream, errored
    stream, errored = nil, nil
    local ok, a, b, c = pcall(fn, ...)
    stream, errored = previous, previous_errored
    if not ok then
      error(a, 0)
    end
    return a, b, c
  end

  local Stream = {}
  Stream.__index = Stream

  -- with(self, fn, ...) calls `fn` with self as the page being streamed.
  local function with(self, fn, ...)
    local previous, previous_errored = stream, errored
    stream, errored = self, nil
    local ok, err = pcall(fn, ...)
    stream, errored = previous, previous_errored
    if not ok then
      error(err, 0)
    end
  end

  -- start(first) starts streaming the page that `first()` renders (without the
  -- children of its <Loading>s): it returns its buffer.
  function B.start(first)
    local self = setmetatable({ pending = {}, regions = {}, queue = {}, last = 0 }, Stream)
    with(self, function() self.buf, self.frame, self.tracked = first() end)
    self.sheets, self.scripts = #css.sheets, core.script_count()
    return self
  end

  -- has_pending() is whether any <Loading> is left to render (see step).
  function Stream:has_pending()
    return #self.pending > 0
  end

  local function settle(p)
    local region = p.region
    errored = p.errored
    local ok, err = core.try(p.own, p.f, p.props.children, false, p.f.id)
    region.pending = nil
    if ok then
      if p.entry then p.entry.children = p.f.children end
      enqueue(region)
      return
    end
    local e = p.errored
    while e do
      local handled, fallback_err = pcall(fail, e, err)
      if handled then
        if e.entry then e.entry.children = e.f.children end
        enqueue(e.region)
        return
      end
      err, e = fallback_err, e.outer
    end
    clear(p.own, p.f)
    enqueue(region)
    error(err, 0)
  end

  -- step() renders the next <Loading>. An error that no <Errored> handled is
  -- raised (and the <Loading> is left empty).
  function Stream:step()
    local p = table.remove(self.pending, 1)
    if p then
      with(self, core.nested, settle, p)
    end
  end

  -- add appends the html of a buffer to `out`, for the browser: with comments
  -- around what can still change, and fallbacks for what's pending.
  local function add(self, buf, out)
    local region = self.regions[buf]
    local mark = core.marked()[buf]
    local pending = region and region.pending
    if region then
      region.queued = false
      out[#out + 1] = '<!--mn:' .. region.n .. '-->'
    end
    for i, part in ipairs(pending and pending.fallback or buf) do
      if type(part) == 'table' then
        add(self, part, out)
      elseif pending or i ~= mark then
        out[#out + 1] = part
      end
    end
    if region then
      out[#out + 1] = '<!--/mn:' .. region.n .. '-->'
    end
  end

  -- shell() returns the page as it is now, with fallbacks.
  function Stream:shell()
    local out = {}
    add(self, self.buf, out)
    return core.compose(table.concat(out))
  end

  -- chunks() returns html that updates a page that was sent (`shell`, and
  -- earlier chunks) to what's been rendered since.
  function Stream:chunks()
    local out = {}
    for _, region in ipairs(self.queue) do
      -- (not if it was sent as part of another one)
      if region.queued then
        local styles = table.concat(css.sheets, '\n', self.sheets + 1)
        if styles ~= '' then
          out[#out + 1] = '<style data-midnight-css>\n' .. styles .. '\n</style>'
        end
        out[#out + 1] = core.scripts(self.scripts + 1)
        self.sheets, self.scripts = #css.sheets, core.script_count()
        out[#out + 1] = '<template>'
        add(self, region.own, out)
        out[#out + 1] = '</template><script>' .. client.SWAP:format(region.n) .. '</script>'
      end
    end
    self.queue = {}
    return table.concat(out)
  end

  -- document() returns the finished page, the same as if it wasn't streamed.
  function Stream:document()
    assert(#self.pending == 0, 'markup: the page is not finished')
    return core.compose(core.finish(self.buf, self.frame, self.tracked))
  end

  return B
end
