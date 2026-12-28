-- midnight.markup.client: the browser side of interactive pages. Part of
-- midnight.markup (see `mount` and `document`).

local M = {}

-- Client side of actions: calls the rpc endpoint w/ the action id and a
-- summary of the event, then updates the page w/ the response (see
-- `dispatch`): each `<template data-midnight-target="id">` replaces the component
-- w/ that id, otherwise it's the whole page. Updates are morphed (w/
-- idiomorph, see `mount`), or swapped if it isn't loaded. Calls are queued, so
-- they run in order. If the server state is gone (ex. after a restart), or the
-- page is out of sync, it reloads.
local CLIENT = [[
(() => {
  const cfg = %s
  let queue = Promise.resolve()
  // submitted is the focused input of a submitted form, and its value then
  const morph = (from, to, submitted) => {
    if (window.Idiomorph) {
      // keeps focus, selection, and what's being typed in the focused input.
      // Only for inputs: idiomorph skips the focused element's children, so
      // ex. a clicked (focused) button's text would never update.
      const active = document.activeElement
      let typing = !!active && active.matches('input, textarea, select, [contenteditable]')
      // a form submitted w/ Enter sent what was typed, so the server's markup
      // wins (ex. clears the input), like when its button is clicked. Unless
      // more was typed while the action ran.
      if (submitted && submitted.el === active && active.value === submitted.value) typing = false
      Idiomorph.morph(from, to, { ignoreActiveValue: typing })
    } else {
      from.replaceWith(to)
    }
  }
  const summarize = (e) => {
    const t = e.target || {}
    const data = { type: e.type }
    if (typeof t.value === 'string') data.value = t.value
    if (t.type === 'checkbox' || t.type === 'radio') data.checked = t.checked
    if (typeof e.key === 'string') data.key = e.key
    if (e.type === 'submit') {
      e.preventDefault()
      data.form = Object.fromEntries(new FormData(t))
    }
    return data
  }
  window.midnight = {
    rpc(id, e) {
      const data = summarize(e)
      const active = document.activeElement
      const submitted = e.type === 'submit' && active && e.target.contains(active)
        ? { el: active, value: active.value }
        : null
      queue = queue.then(async () => {
        const res = await fetch(cfg.rpc ?? location.pathname + location.search, {
          method: 'POST',
          headers: { ...cfg.headers, 'Content-Type': 'application/json' },
          body: JSON.stringify({ id, data }),
        })
        if (res.status === 410) return location.reload()
        if (!res.ok) throw new Error(`midnight.rpc ${id}: ${res.status} ${await res.text()}`)
        const html = await res.text()
        const page = new DOMParser().parseFromString(html, 'text/html')
        const fragments = page.querySelectorAll('template[data-midnight-target]')
        if (fragments.length === 0) {
          if (html.trim() !== '') morph(document.body, page.body, submitted)
          return
        }
        for (const fragment of fragments) {
          const id = CSS.escape(fragment.dataset.midnightTarget)
          const target = document.querySelector(`[data-midnight~="${id}"]`)
          const next = fragment.content.firstElementChild
          if (!target || !next) return location.reload()
          morph(target, next, submitted)
        }
      }).catch(console.error)
    },
  }
})()
]]

-- idiomorph (https://github.com/bigskysoftware/idiomorph) is vendored as
-- `midnight.markup.idiomorph` (midnight preloads it, elsewhere put it next to
-- this file). If it's missing, it's loaded from a cdn instead.
local MORPH_CDN = 'https://unpkg.com/idiomorph@0.8.0/dist/idiomorph.min.js'

local function vendored_morph()
  local ok, source = pcall(require, 'midnight.markup.idiomorph')
  if ok and type(source) == 'string' then
    return { inline = source }
  end
  return { src = MORPH_CDN }
end

-- Puts the <template> before this script in place of what's between the comments
-- <!--mn:N--> and <!--/mn:N--> (see markup/boundary.lua).
M.SWAP = '((n) => { const s = document.currentScript, t = s.previousElementSibling; let a, b; ' ..
  'const w = document.createTreeWalker(document, NodeFilter.SHOW_COMMENT); ' ..
  "while (!b && w.nextNode()) { const c = w.currentNode; if (c.data === 'mn:' + n) a = c; else if (a && c.data === '/mn:' + n) b = c } " ..
  'if (b) { const r = document.createRange(); r.setStartBefore(a); r.setEndAfter(b); r.deleteContents(); r.insertNode(t.content) } ' ..
  't.remove(); s.remove() })(%d)'

M.CLIENT = CLIENT
M.vendored_morph = vendored_morph

return M
