package lua

import (
	"slices"
	"strconv"
	"strings"
)

// midnight: the part of lib/markup.lua that renders plain elements, in Go: their
// tag, attributes, and children. Rendering is mostly that, and each element
// takes a lot of lua. Anything else (components, <script>, tables w/
// metatables, errors) goes back to lua's render_to, so ids, state, and actions
// are only there.
//
// lib/markup.lua has a lua version of all of it, for other lua runtimes. They
// have to render the same html: TestMarkupLuaOnly runs the markup tests w/ it, and
// TestMarkupRenderersMatch compares them.

var markupVoid = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

// markupHNew(Node) returns h, see lib/markup/node.lua (its errors are the same).
func markupHNew(L *LState) int {
	node := L.CheckTable(1)
	L.Push(L.NewFunction(func(L *LState) int {
		tag, props := L.Get(1), L.Get(2)
		n := max(L.GetTop()-2, 0)
		// (the element and its children are one allocation: there are a lot of
		// them, and they're only used together)
		el := &struct {
			node, children LTable
			items          [3]value
		}{}
		children := &el.children
		children.Metatable, children.tableHash = LNil, noHash
		if n > 0 {
			children.array = make([]value, n)
			for i := range children.array {
				if v := L.Get(i + 3); v != LNil {
					children.array[i] = ofLV(v)
				} else {
					children.array[i] = vFalse
				}
			}
		}

		callable := false
		switch tag := tag.(type) {
		case *LNilType:
			// fragments are h(nil, nil, ...): props mean a component that's nil
			if props != LNil {
				L.RaiseError("markup: component is nil (not defined, or not imported?)")
			}
			L.Push(children)
			return 1
		case LString:
		case *LFunction:
			callable = true
		default:
			mt, ok := L.GetMetatable(tag).(*LTable)
			if !ok || L.GetField(mt, "__call") == LNil {
				L.RaiseError("markup: invalid element type (%s)", tag.Type())
			}
			callable = true
		}
		if LVIsFalse(props) {
			props = L.NewTable()
		}
		el.items[0], el.items[1] = ofLV(tag), ofLV(props)
		el.node.Metatable, el.node.tableHash = node, noHash
		if callable {
			L.SetField(props, "children", children)
			el.node.array = el.items[:2:2]
		} else {
			el.items[2] = ofTable(children)
			el.node.array = el.items[:]
		}
		L.Push(&el.node)
		return 1
	}))
	return 1
}

type markupRenderer struct {
	node, raw, json        *LTable // metatables
	renderTo, functionAttr *LFunction
	// html that isn't in a lua buffer yet. Renders nest (ex. a component in an
	// element), each one's is what's after its start.
	b []byte
	// how deep what's being rendered is, in all of the renders (see nest)
	depth int
}

// A browser stops at 512, and lua code at its call stack. This only has to stop
// something that contains itself before Go's stack overflows, which ends the
// process.
const maxMarkupDepth = 10000

// markupRender is one call of render_children or plain_element.
type markupRender struct {
	*markupRenderer
	L     *LState
	buf   *LTable
	start int // in b
	outer int // depth when it started
	path  string
	steps []string // from path to the children being rendered
}

// markupRendererNew(Node, Raw, Json, render_to, function_attr) returns
// render_children and plain_element, see lib/markup.lua.
func markupRendererNew(L *LState) int {
	r := &markupRenderer{
		node: L.CheckTable(1), raw: L.CheckTable(2), json: L.CheckTable(3),
		renderTo: L.CheckFunction(4), functionAttr: L.CheckFunction(5),
	}
	L.Push(L.NewFunction(func(L *LState) int {
		m := markupRender{markupRenderer: r, L: L, buf: L.CheckTable(1), path: L.CheckString(4), start: len(r.b), outer: r.depth}
		defer m.done()
		m.children(L.CheckTable(2), LVAsBool(L.Get(3)))
		m.flush()
		return 0
	}))
	L.Push(L.NewFunction(func(L *LState) int {
		m := markupRender{markupRenderer: r, L: L, buf: L.CheckTable(1), path: L.CheckString(3), start: len(r.b), outer: r.depth}
		defer m.done()
		mark, _ := L.Get(4).(LString)
		done := m.element(L.CheckTable(2), "", string(mark))
		m.flush()
		L.Push(done)
		return 1
	}))
	return 2
}

func (m *markupRender) flush() {
	if len(m.b) > m.start {
		m.buf.Append(LString(m.b[m.start:]))
		m.b = m.b[:m.start]
	}
}

// done drops what wasn't flushed (if there was an error).
func (m *markupRender) done() {
	m.b = m.b[:m.start]
	m.depth = m.outer
}

// nest goes a level deeper, unnest comes back (done does after an error).
func (m *markupRender) nest() {
	if m.depth++; m.depth > maxMarkupDepth {
		m.L.RaiseError("markup: nested more than %d deep, does something contain itself?", maxMarkupDepth)
	}
}

func (m *markupRender) unnest() { m.depth-- }

func (m *markupRender) children(list *LTable, rawText bool) {
	m.nest()
	n := list.Len()
	for i := 1; i <= n; i++ {
		m.child(list.RawGetInt(i), i, rawText)
	}
	m.unnest()
}

// child renders the `i`th child of a list.
func (m *markupRender) child(child LValue, i int, rawText bool) {
	switch child := child.(type) {
	case LString:
		if rawText {
			m.b = append(m.b, child...)
		} else {
			m.b = appendEscaped(m.b, string(child))
		}
	case LNumber:
		m.b = append(m.b, child.String()...)
	case LBool, *LNilType:
	case *LFunction: // lazy child
		m.nest()
		m.L.Push(child)
		m.L.Call(0, 1)
		result := m.L.Get(-1)
		m.L.Pop(1)
		if node, ok := result.(*LTable); ok && node.Metatable == m.node {
			// (its key isn't part of its path, the function doesn't have one)
			m.nodeAt(node, strconv.Itoa(i), rawText)
		} else {
			m.child(result, i, rawText)
		}
		m.unnest()
	case *LTable:
		switch child.Metatable {
		case LNil: // a list
			m.steps = append(m.steps, strconv.Itoa(i))
			m.children(child, rawText)
			m.steps = m.steps[:len(m.steps)-1]
		case m.raw, m.json:
			if html, ok := child.RawGetInt(1).(LString); ok {
				m.b = append(m.b, html...)
			}
		case m.node:
			m.nodeAt(child, m.step(child, i), rawText)
		default:
			m.lua(child, strconv.Itoa(i), rawText)
		}
	default:
		m.lua(child, strconv.Itoa(i), rawText)
	}
}

func (m *markupRender) nodeAt(node *LTable, step string, rawText bool) {
	if m.element(node, step, "") == LFalse {
		m.lua(node, step, rawText)
	}
}

// step is how an element's path continues its parent's, like slot in
// lib/markup.lua.
func (m *markupRender) step(node *LTable, i int) string {
	if props, ok := node.RawGetInt(2).(*LTable); ok {
		if key := props.RawGetString("key"); key != LNil {
			// no spaces, ids are space separated in `data-midnight`
			return "k" + strings.Map(func(r rune) rune {
				if r == ' ' || (r >= '\t' && r <= '\r') {
					return '_'
				}
				return r
			}, m.L.ToStringMeta(key).String())
		}
	}
	return strconv.Itoa(i)
}

// lua renders a child w/ render_to.
func (m *markupRender) lua(child LValue, step string, rawText bool) {
	m.flush()
	path := m.path + "."
	if len(m.steps) > 0 {
		path += strings.Join(m.steps, ".") + "."
	}
	m.L.Push(m.renderTo)
	m.L.Push(m.buf)
	m.L.Push(child)
	m.L.Push(LBool(rawText))
	m.L.Push(LString(path + step))
	m.L.Call(4, 0)
}

// element renders a plain element (step is from m.path to it, "" if it's at
// it), or returns false w/o rendering any of it. If there's a mark, it's added
// to buf on its own, and element returns its index there (true otherwise).
func (m *markupRender) element(node *LTable, step, mark string) LValue {
	tag, ok := node.RawGetInt(1).(LString)
	if !ok || tag == "script" {
		return LFalse
	}
	props, ok := node.RawGetInt(2).(*LTable)
	if !ok || props.Metatable != LNil {
		return LFalse
	}
	children, ok := node.RawGetInt(3).(*LTable)
	void := markupVoid[string(tag)]
	if !ok || (void && children.Len() > 0) {
		return LFalse
	}
	var small [16]strField
	attrs := small[:0]
	for _, f := range props.fields {
		if f.key == "define:vars" && !f.value.isNil() {
			return LFalse
		}
		if f.key == "key" || f.key == "children" || !f.value.truthy() {
			continue
		}
		switch v := f.value.lv().(type) {
		case LString, LNumber, LBool, *LFunction:
		case *LTable:
			if v.Metatable != LNil {
				return LFalse
			}
		default:
			return LFalse
		}
		attrs = append(attrs, f)
	}
	sortFields(attrs)

	m.b = append(m.b, '<')
	m.b = append(m.b, tag...)
	var done LValue = LTrue
	if mark != "" {
		m.flush()
		m.buf.Append(LString(mark))
		done = LNumber(m.buf.Len())
	}
	for _, f := range attrs {
		m.attr(f.key, f.value.lv())
	}
	m.b = append(m.b, '>')
	if void {
		return done
	}
	if step != "" {
		m.steps = append(m.steps, step)
	}
	m.children(children, tag == "style")
	if step != "" {
		m.steps = m.steps[:len(m.steps)-1]
	}
	m.b = append(m.b, "</"...)
	m.b = append(m.b, tag...)
	m.b = append(m.b, '>')
	return done
}

func (m *markupRender) attr(key string, value LValue) {
	var s string
	switch v := value.(type) {
	case LBool:
		m.b = append(m.b, ' ')
		m.b = append(m.b, key...)
		return
	case *LFunction:
		m.L.Push(m.functionAttr)
		m.L.Push(LString(key))
		m.L.Push(v)
		m.L.Call(2, 1)
		if attr, ok := m.L.Get(-1).(LString); ok {
			m.b = append(m.b, attr...)
		}
		m.L.Pop(1)
		return
	case *LTable:
		if key == "style" {
			s = m.style(v)
		} else {
			s = strings.Join(m.class(nil, v), " ")
		}
	default:
		s = value.String()
	}
	m.b = append(m.b, ' ')
	m.b = append(m.b, key...)
	m.b = append(m.b, `="`...)
	m.b = appendEscaped(m.b, s)
	m.b = append(m.b, '"')
}

// style is style_value in lib/markup/node.lua.
func (m *markupRender) style(style *LTable) string {
	var b strings.Builder
	for i, f := range sortedFields(style) {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(f.key)
		b.WriteString(": ")
		b.WriteString(m.L.ToStringMeta(f.value.lv()).String())
	}
	return b.String()
}

// class is append_class in lib/markup/node.lua.
func (m *markupRender) class(parts []string, v LValue) []string {
	switch v := v.(type) {
	case LString, LNumber:
		return append(parts, v.String())
	case *LTable:
		if v.Metatable != LNil {
			return parts
		}
		m.nest()
		for i := 1; v.RawGetInt(i) != LNil; i++ {
			parts = m.class(parts, v.RawGetInt(i))
		}
		for _, f := range sortedFields(v) {
			if f.value.p == nil || f.value.truthy() {
				parts = append(parts, f.key)
			}
		}
		m.unnest()
	}
	return parts
}

func sortFields(fields []strField) {
	slices.SortFunc(fields, func(a, b strField) int { return strings.Compare(a.key, b.key) })
}

// sortedFields returns a table's string keys, sorted.
func sortedFields(tb *LTable) []strField {
	fields := make([]strField, 0, len(tb.fields))
	for _, f := range tb.fields {
		if !f.value.isNil() {
			fields = append(fields, f)
		}
	}
	sortFields(fields)
	return fields
}

func appendEscaped(b []byte, s string) []byte {
	last := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '<':
			esc = "&lt;"
		case '>':
			esc = "&gt;"
		case '"':
			esc = "&quot;"
		case '\'':
			esc = "&#39;"
		default:
			continue
		}
		b = append(b, s[last:i]...)
		b = append(b, esc...)
		last = i + 1
	}
	return append(b, s[last:]...)
}
