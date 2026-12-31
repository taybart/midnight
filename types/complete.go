package types

import (
	"errors"
	"slices"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// ItemKind says what an Item is.
type ItemKind int

const (
	ItemVariable ItemKind = iota
	ItemFunction
	ItemField
	ItemMethod
	ItemClass
	ItemType
	ItemLiteral
)

// Item is something that can be written at the cursor.
type Item struct {
	Name string
	// What to insert, when it isn't Name.
	Insert string
	Kind   ItemKind
	Type   Type // or nil
	// Written after `.`, but a method: `value:name`.
	NeedsColon bool
	// Where it's defined. File is nil when that isn't known.
	File  *File
	Start int
}

// What can end what's being written: a call, the block of an `if t.`, an
// argument, a table constructor, and strings in them.
var cursorEnds = []string{
	"", "()", " {}", ")", " }", " })",
	"'", "')", "' }", "' })", "' {}", "\"", "\")", "\" }", "\" })", "\" {}",
	"/>", "'/>", "\"/>", "}/>", "/>)", "'/>)", "\"/>)",
}

// ParseAt parses a file for completing at offset, by putting a name there. If
// that's a syntax error, it's most often since what's being written isn't done
// yet, so it tries some ways to end it. (Source.Text has the name in it.)
func ParseAt(path, text string, offset int, opts parse.MidnightOptions) *Source {
	for offset < len(text) && isWordByte(text[offset]) {
		offset++
	}
	var best *Source
	bestLine := -2
	for _, end := range cursorEnds {
		src, _, err := Parse(path, text[:offset]+parse.CursorMarker+end+text[offset:], opts)
		if err == nil {
			return src
		}
		line := -1
		var perr *parse.Error
		if src.Types.Info.Cursor != nil && errors.As(err, &perr) {
			line = perr.Pos.Line
			if line == parse.EOF {
				line = strings.Count(text, "\n") + 1
			}
		}
		if line > bestLine {
			best, bestLine = src, line
		}
	}
	return best
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// NameAtCursor reports whether the cursor is where a variable can be.
func (f *File) NameAtCursor() bool {
	return f.info.Cursor != nil && f.info.Cursor.Kind == parse.CursorName
}

func isCursor(name string) bool { return strings.Contains(name, parse.CursorMarker) }

// Complete returns what can be written at the cursor, in a file from ParseAt.
func (f *File) Complete() []Item {
	c := f.info.Cursor
	if c == nil {
		if items, ok := f.completeDestructure(); ok {
			return items
		}
		return f.completeString()
	}
	switch c.Kind {
	case parse.CursorField, parse.CursorMethod:
		object := f.expr(c.Object)
		items := memberItems(object, c.Kind == parse.CursorMethod)
		if c.Kind == parse.CursorField {
			for i := range items {
				items[i].NeedsColon = needsColon(object, items[i])
			}
		}
		return items
	case parse.CursorProp:
		return f.completeProp(c.Table)
	case parse.CursorType:
		return f.completeType(c.Module)
	}
	items := f.completeKey(c)
	if t := f.expected[c.Expr]; t != nil {
		for _, l := range literals(t()) {
			items = append(items, Item{Name: l.String(), Kind: ItemLiteral, Type: l})
		}
	}
	return append(items, f.namesInScope(c)...)
}

func memberItem(m *Member) Item {
	t := m.Type()
	item := Item{Name: m.Name, Kind: ItemField, Type: t, File: m.File, Start: m.Start}
	if _, ok := t.(*ClassTable); ok {
		item.Kind = ItemClass
	} else if m.IsMethod {
		item.Kind = ItemMethod
	} else if funcOf(t) != nil {
		item.Kind = ItemFunction
	}
	return item
}

// needsColon reports whether a function of object takes it as `self`. Not for a
// class (`Animal.speak(pet)`), or a function that only could (`t.f(x)`).
func needsColon(object Type, item Item) bool {
	for _, part := range partsOf(withoutNil(object)) {
		switch t := expand(part).(type) {
		case *Instance, *Table:
			fn := funcOf(item.Type)
			if item.Kind != ItemMethod && (fn == nil || len(fn.Params) == 0 || fn.Params[0].Name != "self") {
				return false
			}
		case *Basic, *Literal: // (`string.upper(s: string)` is a method of strings)
			fn := funcOf(item.Type)
			if fn == nil || len(fn.Params) == 0 || !canBe(t, fn.Params[0].Type, 0) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// memberItems returns the fields of t (or for isMethod, after `:`, the ones that
// can be called that way): fields, functions, then metamethods.
func memberItems(t Type, isMethod bool) []Item {
	var items []Item
	isInstance := slices.ContainsFunc(partsOf(t), func(t Type) bool {
		_, ok := expand(t).(*Instance)
		return ok
	})
	for _, m := range Members(t) {
		if isInstance && m.IsStatic {
			continue
		}
		item := memberItem(m)
		if isMethod && !m.IsMethod && item.Kind != ItemFunction && item.Type != Type(Any) {
			continue
		}
		items = append(items, item)
	}
	rank := func(item Item) int {
		switch {
		case strings.HasPrefix(item.Name, "__"):
			return 2
		case item.Kind == ItemField:
			return 0
		}
		return 1
	}
	slices.SortStableFunc(items, func(a, b Item) int { return rank(a) - rank(b) })
	return items
}

// completeKey returns the fields a table constructor can have, when the cursor
// is where a key would be: `local t: Todo = { | }`.
func (f *File) completeKey(c *parse.Cursor) []Item {
	table, ok := c.Table.(*ast.TableExpr)
	if !ok || f.expected[table] == nil {
		return nil
	}
	isKey := false
	has := map[string]bool{}
	for _, field := range table.Fields {
		if key, ok := field.Key.(*ast.StringExpr); ok {
			has[key.Value] = true
		}
		isKey = isKey || field.Key == nil && field.Value == c.Expr
	}
	if !isKey {
		return nil
	}
	var items []Item
	for _, m := range Members(f.expected[table]()) {
		if !has[m.Name] {
			item := memberItem(m)
			item.Kind, item.Insert = ItemField, m.Name+" = "
			items = append(items, item)
		}
	}
	return items
}

// completeDestructure returns the fields of a value being destructured:
// `local { | } = require('todos')`.
func (f *File) completeDestructure() ([]Item, bool) {
	for i := range f.info.Decls {
		d := &f.info.Decls[i]
		if !isCursor(d.Key) {
			continue
		}
		has := map[string]bool{}
		for _, other := range f.info.Decls {
			if other.Key != "" && len(d.Values) > 0 && len(other.Values) > 0 && other.Values[0] == d.Values[0] {
				has[other.Key] = true
			}
		}
		items := memberItems(f.declValue(d), false)
		return slices.DeleteFunc(items, func(item Item) bool { return has[item.Name] }), true
	}
	return nil, false
}

// completeString returns the strings that the one the cursor is in can be.
func (f *File) completeString() []Item {
	for expr, t := range f.expected {
		s, ok := expr.(*ast.StringExpr)
		if !ok || !isCursor(s.Value) {
			continue
		}
		var items []Item
		for _, l := range literals(t()) {
			if l.IsString {
				items = append(items, Item{Name: l.Value, Kind: ItemLiteral, Type: l})
			}
		}
		return items
	}
	return nil
}

func (f *File) namesInScope(c *parse.Cursor) []Item {
	var items []Item
	seen := map[string]bool{}
	add := func(m *Member) {
		if seen[m.Name] || isCursor(m.Name) {
			return
		}
		seen[m.Name] = true
		item := memberItem(m)
		if item.Kind == ItemField {
			item.Kind = ItemVariable
		}
		items = append(items, item)
	}
	inScope := slices.Clone(c.InScope)
	slices.Sort(inScope)
	for _, i := range slices.Backward(inScope) { // (the nearest first)
		add(f.declMember(i))
	}
	if c.Self != nil {
		add(&Member{Name: "self", value: f.lazy(func() Type { return f.self(c.Self) })})
	}
	if c.Super != nil && c.Super.Parent != nil {
		add(&Member{Name: "super", value: f.lazy(func() Type { return f.expr(c.Super.Parent) })})
	}
	for i, d := range f.Symbols.Decls { // (usable before they're declared)
		if d.Scope == "module" {
			add(f.declMember(i))
		}
	}
	all := []map[string]*Member{f.globals, f.world.std().globals}
	if lib := f.world.Library; lib != nil {
		all = append(all, lib.allGlobals())
	}
	for _, globals := range all {
		names := []string{}
		for name := range globals {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			add(globals[name])
		}
	}
	return items
}

func (f *File) completeType(module string) []Item {
	if module != "" {
		if m := f.moduleNamed(module); m != nil {
			return m.typeItems()
		}
		var items []Item
		if lib := f.world.Library; lib != nil {
			for _, name := range lib.typeNames() {
				if rest, ok := strings.CutPrefix(name, module+"."); ok {
					items = append(items, Item{Name: rest, Kind: ItemType})
				}
			}
		}
		return items
	}
	items := f.typeItems()
	for _, name := range []string{"string", "number", "boolean", "any", "nil", "unknown", "never"} {
		items = append(items, Item{Name: name, Kind: ItemType})
	}
	for i, d := range f.Symbols.Decls { // (`http` in `http.Request`)
		if d.Require != "" && d.Key == "" {
			items = append(items, Item{Name: d.Name, Kind: ItemVariable, Type: f.Decl(i)})
		}
	}
	items = append(items, f.world.std().typeItems()...)
	if lib := f.world.Library; lib != nil {
		for _, name := range lib.typeNames() {
			items = append(items, Item{Name: name, Kind: ItemType})
		}
	}
	return items
}

// typeItems returns the types a file declares: `type`s and classes.
func (f *File) typeItems() []Item {
	var items []Item
	for i := range f.Types.Spans {
		if span := &f.Types.Spans[i]; span.Name != "" && !isCursor(span.Name) {
			start, _ := f.typeNamePos(span.Name)
			items = append(items, Item{Name: span.Name, Kind: ItemType, Type: f.typeOf(span), File: f, Start: start})
		}
	}
	for i, d := range f.Symbols.Decls {
		if class, ok := f.Decl(i).(*ClassTable); ok {
			items = append(items, Item{Name: d.Name, Kind: ItemClass, Type: class, File: f, Start: d.Start})
		}
	}
	return items
}
