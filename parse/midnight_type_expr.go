package parse

import (
	"strconv"
	"strings"
)

// TypeExpr is a type as written in Midnight source (see midnight_types.go).
// String returns it as source.
type TypeExpr interface {
	String() string
}

// TypeName is a named type, ex. `string`, `nil`, `http.Request`, or
// `Map<string, T>`.
type TypeName struct {
	Name string
	Args []TypeExpr
}

// TypeLiteral is the type of one value: a string, number, or boolean.
type TypeLiteral struct {
	Value    string
	IsString bool
}

// TypeOptional is `T?`.
type TypeOptional struct{ Type TypeExpr }

// TypeArray is `T[]`.
type TypeArray struct{ Elem TypeExpr }

// TypeUnion is `A | B`.
type TypeUnion struct{ Types []TypeExpr }

// TypeTable is `{ name: T, [K]: V }`.
type TypeTable struct{ Fields []TypeField }

// TypeField is a field of a TypeTable: Name, or Key for `[K]: V`.
type TypeField struct {
	Name string
	Key  TypeExpr
	Type TypeExpr
	// Where the name is in the source (byte offsets).
	Start, End int
}

// TypeFunction is `(a: A, ...: B) -> R`.
type TypeFunction struct {
	TypeParams []string // (only in `---@` comments)
	Params     []TypeParam
	Return     TypeExpr
}

// TypeParam is a parameter of a TypeFunction (Name is "" when it isn't named),
// or one of the types in a TypePack.
type TypeParam struct {
	Name     string
	IsVararg bool
	Type     TypeExpr
}

// TypePack is what a function that doesn't return exactly one value returns:
// `(A, B)`, or `()` for nothing.
type TypePack struct{ Types []TypeParam }

func joinTypes[T TypeExpr](types []T, sep string) string {
	parts := make([]string, len(types))
	for i, t := range types {
		parts[i] = t.String()
	}
	return strings.Join(parts, sep)
}

// typeOperand returns t as the operand of `?`, `[]`, or `|`.
func typeOperand(t TypeExpr, inUnion bool) string {
	switch t.(type) {
	case *TypeFunction:
		return "(" + t.String() + ")"
	case *TypeUnion:
		if !inUnion {
			return "(" + t.String() + ")"
		}
	}
	return t.String()
}

func (t *TypeName) String() string {
	if len(t.Args) == 0 {
		return t.Name
	}
	return t.Name + "<" + joinTypes(t.Args, ", ") + ">"
}

func (t *TypeLiteral) String() string {
	if t.IsString {
		return strconv.Quote(t.Value)
	}
	return t.Value
}

func (t *TypeOptional) String() string { return typeOperand(t.Type, false) + "?" }

func (t *TypeArray) String() string { return typeOperand(t.Elem, false) + "[]" }

func (t *TypeUnion) String() string {
	parts := make([]string, len(t.Types))
	for i, u := range t.Types {
		parts[i] = typeOperand(u, true)
	}
	return strings.Join(parts, " | ")
}

func (t *TypeTable) String() string {
	if len(t.Fields) == 0 {
		return "{}"
	}
	return "{ " + joinTypes(t.Fields, ", ") + " }"
}

func (f TypeField) String() string {
	if f.Key != nil {
		return "[" + f.Key.String() + "]: " + f.Type.String()
	}
	return f.Name + ": " + f.Type.String()
}

func (t *TypeFunction) String() string {
	return "(" + joinTypes(t.Params, ", ") + ") -> " + t.Return.String()
}

func (p TypeParam) String() string {
	switch {
	case p.IsVararg:
		return "...: " + p.Type.String()
	case p.Name != "":
		return p.Name + ": " + p.Type.String()
	}
	return p.Type.String()
}

func (t *TypePack) String() string { return "(" + joinTypes(t.Types, ", ") + ")" }
