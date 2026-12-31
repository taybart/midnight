package types

import (
	"strings"

	"github.com/taybart/midnight/parse"
)

// The types in `---@` comments, as lua-language-server writes them
// (`fun(a: string, b?: integer): boolean`, `table<string, T[]>`), are parsed to
// the same parse.TypeExprs that Midnight's are.

// commentType parses types in a comment. It never fails: what it can't read
// ends the type.
type commentType struct {
	s string
	i int
	// Where s is in the file, for the positions of fields.
	offset int
	// Called with each name of a type.
	onName func(name string, start, end int)
	// Called with the type parameters of a function, `fun<T>(...)`.
	onVars func(names []string)
	// What `self` is, or "".
	self string
}

var (
	anyType      = &parse.TypeName{Name: "any"}
	anyVararg    = parse.TypeParam{IsVararg: true, Type: anyType}
	anyTable     = &parse.TypeTable{Fields: []parse.TypeField{{Key: anyType, Type: anyType}}}
	anyFunction  = &parse.TypeFunction{Params: []parse.TypeParam{anyVararg}, Return: &parse.TypePack{Types: []parse.TypeParam{anyVararg}}}
	commentNames = map[string]parse.TypeExpr{
		"integer": &parse.TypeName{Name: "number"}, "table": anyTable, "function": anyFunction,
		"thread": anyType, "userdata": anyType, "lightuserdata": anyType, "void": &parse.TypeName{Name: "nil"},
	}
)

func (p *commentType) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

// is checks for sym next, without consuming it.
func (p *commentType) is(sym string) bool {
	p.space()
	return strings.HasPrefix(p.s[p.i:], sym)
}

func (p *commentType) accept(sym string) bool {
	if p.is(sym) {
		p.i += len(sym)
		return true
	}
	return false
}

func isNameByte(c byte) bool { return isWordByte(c) || c == '.' || c >= 0x80 }

// word consumes a (dotted) name, or returns "".
func (p *commentType) word() string {
	p.space()
	start := p.i
	if strings.HasPrefix(p.s[p.i:], "...") {
		return ""
	}
	for p.i < len(p.s) && isNameByte(p.s[p.i]) {
		p.i++
	}
	for p.i > start && p.s[p.i-1] == '.' { // (the end of a sentence)
		p.i--
	}
	return p.s[start:p.i]
}

// peekLabel checks for `name:` or `name?:` next.
func (p *commentType) peekLabel() bool {
	old := p.i
	defer func() { p.i = old }()
	if p.word() == "" {
		return false
	}
	p.accept("?")
	return p.is(":")
}

// typ parses a type, or returns nil if there isn't one. inList says it's in a
// list, where a `,` after a function's return type isn't another one it returns
// when a name comes next.
func (p *commentType) typ(inList bool) parse.TypeExpr {
	p.accept("|")
	first := p.operand(inList)
	if first == nil {
		return nil
	}
	types := []parse.TypeExpr{first}
	for {
		old := p.i
		if p.accept("&") { // (only the first type of an intersection counts)
			if p.operand(inList) == nil {
				p.i = old
				break
			}
			continue
		}
		if !p.accept("|") {
			p.i = old
			break
		}
		t := p.operand(inList)
		if t == nil {
			p.i = old
			break
		}
		types = append(types, t)
	}
	if len(types) == 1 {
		return first
	}
	return &parse.TypeUnion{Types: types}
}

func (p *commentType) operand(inList bool) parse.TypeExpr {
	t := p.primary(inList)
	for t != nil && p.i < len(p.s) {
		switch rest := p.s[p.i:]; {
		case strings.HasPrefix(rest, "[]"):
			p.i += 2
			t = &parse.TypeArray{Elem: t}
			continue
		case rest[0] == '?':
			p.i++
			t = &parse.TypeOptional{Type: t}
			continue
		case strings.HasPrefix(rest, "..."):
			p.i += 3
		}
		break
	}
	return t
}

func (p *commentType) primary(inList bool) parse.TypeExpr {
	p.space()
	if p.i >= len(p.s) {
		return nil
	}
	switch c := p.s[p.i]; {
	case c == '(':
		p.i++
		t := p.typ(false)
		p.accept(")")
		return t
	case c == '{':
		p.i++
		return p.table()
	case c == '[': // (a tuple)
		p.i++
		var types []parse.TypeExpr
		for t := p.typ(true); t != nil; t = p.typ(true) {
			types = append(types, t)
			if !p.accept(",") {
				break
			}
		}
		p.accept("]")
		if types == nil {
			return nil
		}
		return &parse.TypeArray{Elem: &parse.TypeUnion{Types: types}}
	case c == '\'' || c == '"' || c == '`':
		end := strings.IndexByte(p.s[p.i+1:], c)
		if end < 0 {
			return nil
		}
		value := p.s[p.i+1 : p.i+1+end]
		p.i += end + 2
		if c == '`' {
			return &parse.TypeName{Name: value}
		}
		// (`'"a"'` is an older way to write `'a'`)
		if n := len(value); n >= 2 && (value[0] == '"' || value[0] == '\'') && value[n-1] == value[0] {
			value = value[1 : n-1]
		}
		return &parse.TypeLiteral{Value: value, IsString: true}
	case c >= '0' && c <= '9', c == '-' && p.i+1 < len(p.s) && p.s[p.i+1] >= '0' && p.s[p.i+1] <= '9':
		start := p.i
		p.i++
		for p.i < len(p.s) && isNameByte(p.s[p.i]) {
			p.i++
		}
		return &parse.TypeLiteral{Value: p.s[start:p.i]}
	}

	start := p.i
	name := p.word()
	switch name {
	case "":
		return nil
	case "async", "keyof":
		if t := p.operand(inList); t != nil && name == "async" {
			return t
		}
		return anyType
	case "true", "false":
		return &parse.TypeLiteral{Value: name}
	case "fun":
		if p.is("(") || p.is("<") {
			return p.function(inList)
		}
	case "self":
		if p.self == "" {
			return anyType
		}
		return &parse.TypeName{Name: p.self}
	}
	hasArgs := p.i < len(p.s) && p.s[p.i] == '<'
	if t := commentNames[name]; t != nil && !hasArgs {
		return t
	}
	if p.onName != nil {
		p.onName(name, start, p.i)
	}
	t := &parse.TypeName{Name: name}
	if hasArgs {
		p.i++
		for arg := p.typ(true); arg != nil; arg = p.typ(true) {
			t.Args = append(t.Args, arg)
			if !p.accept(",") {
				break
			}
		}
		p.accept(">")
		if name == "table" {
			if len(t.Args) != 2 {
				return anyTable
			}
			return &parse.TypeTable{Fields: []parse.TypeField{{Key: t.Args[0], Type: t.Args[1]}}}
		}
	}
	return t
}

// table parses the rest of `{ a: T, b?: U, [K]: V }`.
func (p *commentType) table() parse.TypeExpr {
	t := &parse.TypeTable{}
	for !p.accept("}") {
		field := parse.TypeField{}
		if p.is("[") {
			p.i++
			p.key(&field)
		} else {
			p.space()
			field.Start = p.offset + p.i
			field.Name = p.word()
			field.End = p.offset + p.i
			if field.Name == "" {
				break
			}
		}
		optional := p.accept("?")
		field.Type = anyType
		if p.accept(":") {
			if typ := p.typ(true); typ != nil {
				field.Type = typ
			}
		} else if field.Key == nil { // (`{ T, U }`)
			field.Key, field.Type = &parse.TypeName{Name: "number"}, &parse.TypeName{Name: field.Name}
			field.Name = ""
		}
		if optional {
			field.Type = optionalType(field.Type)
		}
		t.Fields = append(t.Fields, field)
		if !p.accept(",") && !p.accept(";") {
			p.accept("}")
			break
		}
	}
	return t
}

// key parses the rest of `[K]`, where a string is the field's name.
func (p *commentType) key(field *parse.TypeField) {
	start := p.offset + p.i
	key := p.typ(true)
	if key == nil {
		key = anyType
	}
	p.accept("]")
	if l, ok := key.(*parse.TypeLiteral); ok && l.IsString {
		field.Name, field.Start, field.End = l.Value, start+1, start+1+len(l.Value)
		return
	}
	field.Key = key
}

func optionalType(t parse.TypeExpr) parse.TypeExpr {
	if _, ok := t.(*parse.TypeOptional); ok {
		return t
	}
	return &parse.TypeOptional{Type: t}
}

// function parses what's after `fun`.
func (p *commentType) function(inList bool) parse.TypeExpr {
	fn := &parse.TypeFunction{}
	if fn.TypeParams = p.typeParams(); fn.TypeParams != nil && p.onVars != nil {
		p.onVars(fn.TypeParams)
	}
	p.accept("(")
	for !p.accept(")") {
		param := parse.TypeParam{Type: anyType}
		if p.accept("...") {
			param.IsVararg = true
		} else if param.Name = p.word(); param.Name == "" {
			break
		}
		optional := p.accept("?")
		if p.accept(":") || param.IsVararg {
			if t := p.typ(true); t != nil {
				param.Type = t
			}
		}
		if optional {
			param.Type = optionalType(param.Type)
		}
		fn.Params = append(fn.Params, param)
		if !p.accept(",") {
			p.accept(")")
			break
		}
	}
	pack := &parse.TypePack{}
	fn.Return = pack
	if !p.accept(":") {
		return fn
	}
	for {
		t := parse.TypeParam{}
		if p.accept("...") {
			t.IsVararg = true
			p.accept(":")
		} else if p.peekLabel() { // (`fun(): ok: boolean`)
			p.word()
			p.accept("?")
			p.accept(":")
		}
		if t.Type = p.typ(inList); t.Type == nil {
			if !t.IsVararg {
				break
			}
			t.Type = anyType
		}
		pack.Types = append(pack.Types, t)
		old := p.i
		if !p.accept(",") {
			break
		}
		if inList && (p.peekLabel() || p.is("...") || p.is("[")) {
			p.i = old
			break
		}
	}
	if len(pack.Types) == 1 && !pack.Types[0].IsVararg {
		fn.Return = pack.Types[0].Type
	}
	return fn
}

// typeParams parses `<T, U: table>`, if there is one.
func (p *commentType) typeParams() (names []string) {
	if p.i >= len(p.s) || p.s[p.i] != '<' {
		return nil
	}
	p.i++
	for {
		name := p.word()
		if name == "" {
			break
		}
		names = append(names, name)
		p.accept("...") // (`V...` is any number of types)
		if p.accept(":") {
			p.typ(true)
		}
		if !p.accept(",") {
			break
		}
	}
	p.accept(">")
	return names
}

// rest returns what's after the type: its description.
func (p *commentType) rest() string {
	s := strings.TrimSpace(p.s[p.i:])
	for _, mark := range []string{"--", "#", "- ", ": "} {
		s = strings.TrimPrefix(s, mark)
	}
	return strings.TrimSpace(s)
}
