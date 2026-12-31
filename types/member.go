package types

import "sync"

// Members returns the fields of a value of type t (of any of the types in a
// union). A class's members come before its parent's.
func Members(t Type) []*Member {
	var out []*Member
	seen := map[string]bool{}
	eachMember(t, 0, func(m *Member) bool {
		if !seen[m.Name] {
			seen[m.Name] = true
			out = append(out, m)
		}
		return true
	})
	return out
}

// Find returns the field of a value of type t, or nil.
func Find(t Type, name string) *Member {
	var found *Member
	eachMember(t, 0, func(m *Member) bool {
		if m.Name == name {
			found = m
		}
		return found == nil
	})
	return found
}

// eachMember calls fn with t's members until it returns false.
func eachMember(t Type, depth int, fn func(*Member) bool) bool {
	if depth > 10 { // (a class that extends itself)
		return true
	}
	each := func(members []*Member) bool {
		for _, m := range members {
			if !fn(m) {
				return false
			}
		}
		return true
	}
	parent := func(p func() Type) bool { return p == nil || eachMember(p(), depth+1, fn) }

	t = expand(t)
	if l, ok := t.(*Literal); ok {
		t = l.base()
	}
	if t == Type(String) {
		t = stringLib()
	}
	switch t := t.(type) {
	case *Union:
		for _, t := range t.Types {
			if !eachMember(t, depth+1, fn) {
				return false
			}
		}
	case *Table:
		return each(t.Fields) && parent(t.parent)
	case *ClassTable:
		for _, m := range t.Class.Members {
			if !m.IsInstance && !fn(m) {
				return false
			}
		}
		return parent(t.Class.parent)
	case *Instance:
		return each(t.Class.Members) && parent(func() Type {
			if t.Class.parent == nil {
				return Nil
			}
			return instanceOf(t.Class.parent())
		})
	}
	return true
}

// instanceOf returns the type of what class t makes.
func instanceOf(t Type) Type {
	if c, ok := expand(t).(*ClassTable); ok {
		return &Instance{c.Class}
	}
	return t
}

// index returns the types of the keys and values of t's items (not its fields),
// or nil when it has none.
func (t *Table) index() (key, value Type) {
	if len(t.items) == 0 {
		if t.isClass && t.Value == nil && t.parent != nil {
			if parent, ok := expand(t.parent()).(*Table); ok && parent != t {
				return parent.index()
			}
		}
		return t.Key, t.Value
	}
	var keys, values []Type
	if t.Value != nil {
		keys, values = append(keys, t.Key), append(values, t.Value)
	}
	for i, item := range t.items {
		if i == 30 && !t.isChecked() { // (enough to tell)
			break
		}
		if item.key == nil {
			keys = append(keys, Number)
		} else {
			keys = append(keys, item.key())
		}
		values = append(values, item.value())
	}
	return union(keys...), union(values...)
}

// valueFor returns the type of the values with a key of type key, or nil when t
// has none.
func (t *Table) valueFor(key Type) Type {
	if t.isClass && len(t.indexes) == 0 && t.parent != nil {
		if parent, ok := expand(t.parent()).(*Table); ok && parent != t {
			return parent.valueFor(key)
		}
	}
	if len(t.indexes) > 1 {
		for _, index := range t.indexes {
			for _, part := range partsOf(index[0]) {
				if l, ok := part.(*Literal); ok && l.String() != key.String() {
					part = l.base()
					if _, isLiteral := key.(*Literal); isLiteral {
						continue
					}
				}
				if part == key || part == Type(Any) || part.String() == key.String() {
					return index[1]
				}
			}
		}
		if l, ok := key.(*Literal); ok {
			return t.valueFor(l.base())
		}
	}
	_, value := t.index()
	return value
}

func (t *Table) isChecked() bool { return t.world != nil && t.world.Check }

// indexOf returns the types of all keys and values of a table, including its
// fields (any if it isn't one).
func indexOf(t Type) (key, value Type) {
	table, ok := expand(t).(*Table)
	if !ok {
		return Any, Any
	}
	key, value = table.index()
	if len(table.Fields) == 0 {
		if value == nil {
			return Any, Any
		}
		return key, value
	}
	keys, values := []Type{String}, []Type{}
	if value != nil {
		keys, values = append(keys, key), append(values, value)
	}
	for i, m := range table.Fields {
		if i == 30 && !table.isChecked() {
			break
		}
		values = append(values, m.Type())
	}
	return union(keys...), union(values...)
}

// addMember adds a field that's assigned in the source to the parts of t made
// there, by a file in w. When there is one already, value counts if it starts as
// nil.
func (w *World) addMember(t Type, m *Member) {
	for _, part := range partsOf(t) {
		if n, ok := part.(*Named); ok {
			// (not a copy, with its type parameters replaced)
			if table, ok := n.file.typeOf(n.span).(*Table); ok && table.isClass {
				part = table
			}
		}
		var members *[]*Member
		switch part := part.(type) {
		case *Table:
			if (part.inferred || part.isClass) && part.world == w {
				members = &part.Fields
			}
		case *ClassTable:
			if part.Class.world == w {
				members = &part.Class.Members
			}
		case *Instance:
			if part.Class.world == w {
				members = &part.Class.Members
			}
		}
		if members == nil {
			continue
		}
		if old := Find(part, m.Name); old != nil {
			old.value.assigned = append(old.value.assigned, m.value.eval)
			continue
		}
		added := *m
		_, added.IsInstance = part.(*Instance)
		*members = append(*members, &added)
	}
}

// addItem adds an item that's assigned in the source to the parts of t that are
// tables made there.
func (w *World) addItem(t Type, item tableItem) {
	for _, part := range partsOf(t) {
		switch part := part.(type) {
		case *Table:
			if part.inferred && part.world == w {
				part.items = append(part.items, item)
			}
		case *ClassTable: // (`Animal[name] = x`)
			part.Class.isOpen = part.Class.isOpen || part.Class.world == w
		case *Instance:
			part.Class.isOpen = part.Class.isOpen || part.Class.world == w
		}
	}
}

// literals returns the values of the literals in t.
func literals(t Type) []*Literal {
	var out []*Literal
	for _, part := range partsOf(t) {
		if l, ok := part.(*Literal); ok {
			out = append(out, l)
		}
	}
	return out
}

// stringLib has the members of a string: the string library.
var stringLib func() Type

func init() {
	stringLib = sync.OnceValue(func() Type { return new(World).std().globals["string"].Type() })
}
