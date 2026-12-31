package types

import "strings"

// Printing types as Midnight source.

const (
	maxPrintedDepth  = 3
	maxPrintedFields = 6
	maxPrintedTypes  = 12
)

func (t *Basic) String() string      { return t.Name }
func (t *Var) String() string        { return t.Name }
func (t *Literal) String() string    { return format(t, 0) }
func (t *Union) String() string      { return format(t, 0) }
func (t *Named) String() string      { return format(t, 0) }
func (t *Func) String() string       { return format(t, 0) }
func (t *Table) String() string      { return format(t, 0) }
func (t *Instance) String() string   { return t.Class.Name }
func (t *ClassTable) String() string { return "class " + t.Class.Name }

func format(t Type, depth int) string {
	switch t := t.(type) {
	case *Literal:
		if t.IsString {
			return "'" + strings.ReplaceAll(t.Value, "'", "\\'") + "'"
		}
		return t.Value
	case *Named:
		if len(t.Args) == 0 {
			return t.Name
		}
		if t.Name == "ClassNames" && t.file.IsBuiltin() { // (not the whole stylesheet)
			return format(expand(t), depth)
		}
		args := make([]string, len(t.Args))
		for i, arg := range t.Args {
			args[i] = format(arg, depth+1)
		}
		return t.Name + "<" + strings.Join(args, ", ") + ">"
	case *Union:
		return formatUnion(t, depth)
	case *Func:
		if depth > maxPrintedDepth {
			return "(...) -> ..."
		}
		return formatParams(t, depth) + " -> " + formatReturns(t, depth)
	case *Table:
		return formatTable(t, depth)
	}
	return t.String()
}

// operand formats t before `[]` or `?`.
func operand(t Type, depth int) string {
	s := format(t, depth)
	switch t.(type) {
	case *Func, *Union:
		return "(" + s + ")"
	}
	return s
}

func formatUnion(t *Union, depth int) string {
	types := t.Types
	isOptional := types[len(types)-1] == Type(Nil)
	if isOptional {
		types = types[:len(types)-1]
	}
	if isOptional && len(types) == 1 {
		return operand(types[0], depth) + "?"
	}
	parts := []string{}
	for i, t := range types {
		if i == maxPrintedTypes {
			parts = append(parts, "...")
			break
		}
		if _, ok := t.(*Func); ok {
			parts = append(parts, operand(t, depth))
		} else {
			parts = append(parts, format(t, depth))
		}
	}
	if isOptional {
		parts = append(parts, "nil")
	}
	return strings.Join(parts, " | ")
}

func formatTable(t *Table, depth int) string {
	key, value := t.index()
	if value != nil && len(t.Fields) == 0 && key == Type(Number) {
		if depth > maxPrintedDepth {
			return "{...}[]"
		}
		return operand(value, depth) + "[]"
	}
	if value == nil && len(t.Fields) == 0 {
		return "{}"
	}
	if depth >= maxPrintedDepth {
		return "{ ... }"
	}
	parts := []string{}
	for _, m := range t.Fields {
		if len(parts) == maxPrintedFields {
			parts = append(parts, "...")
			break
		}
		parts = append(parts, m.Name+": "+format(m.Type(), depth+1))
	}
	if value != nil {
		parts = append(parts, "["+format(key, depth+1)+"]: "+format(value, depth+1))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func formatParams(t *Func, depth int) string {
	parts := []string{}
	for _, p := range t.Params {
		pt := p.Type
		if p.HasDefault && pt != Type(Any) {
			pt = union(pt, Nil)
		}
		s := format(pt, depth+1)
		if p.Name != "" {
			s = p.Name + ": " + s
		}
		parts = append(parts, s)
	}
	if t.Vararg != nil {
		parts = append(parts, "...: "+format(t.Vararg, depth+1))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func formatReturns(t *Func, depth int) string {
	r := t.returns()
	if len(r.list) == 1 && r.rest == nil {
		if _, ok := r.list[0].(*Func); ok {
			return operand(r.list[0], depth+1)
		}
		return format(r.list[0], depth+1)
	}
	parts := []string{}
	for _, t := range r.list {
		parts = append(parts, format(t, depth+1))
	}
	if r.rest != nil {
		parts = append(parts, "...: "+format(r.rest, depth+1))
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// Signature returns a function as it's declared: `name(a: string): number`.
func Signature(name string, t *Func) string {
	s := name
	if len(t.TypeParams) > 0 {
		s += "<" + strings.Join(t.TypeParams, ", ") + ">"
	}
	s += formatParams(t, 0)
	if r := t.returns(); len(r.list) > 0 || r.rest != nil {
		s += ": " + formatReturns(t, 0)
	}
	return s
}
