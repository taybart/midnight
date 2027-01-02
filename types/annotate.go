package types

import (
	"slices"
	"strings"

	"github.com/taybart/midnight/ast"
	"github.com/taybart/midnight/parse"
)

// Annotations: the `---@` comments lua-language-server reads, in Lua and
// Midnight files. They're added to what the parser found (parse.Info) as if
// they had been written in Midnight, where there's no Midnight type already.

// luaClass is what a class declared in comments is (as the Type of its
// parse.TypeSpan). All of the ones with its name are one class.
type luaClass struct {
	name    string
	parents []parse.TypeExpr
	fields  []parse.TypeField
	calls   []parse.TypeExpr // `---@overload`
	value   *ast.TableExpr   // the table it's on (`local M = {}`), or nil
}

func (c *luaClass) String() string { return c.name }

// luaEnum is the type of the values in a table (`---@enum`).
type luaEnum struct {
	name  string
	value *ast.TableExpr
}

func (e *luaEnum) String() string { return e.name }

// luaModule is what requiring a module returns (`---@module 'name'`).
type luaModule struct{ name string }

func (m *luaModule) String() string { return m.name }

type annotator struct {
	src  *Source
	info *parse.Info

	funcs   map[int][]*ast.FunctionExpr // by line
	decls   map[int][]int
	assigns map[int][]*parse.AssignInfo
	keys    map[int][]*parse.FieldRef // in table constructors
	members map[int][]*parse.MemberInfo
}

// block is a run of comments, and what its tags say about the line after it.
type block struct {
	class    *luaClass
	enum     *luaEnum
	alias    *parse.TypeUnion // that's given in `---|` lines
	types    []parse.TypeExpr
	params   []parse.TypeParam
	returns  []parse.TypeParam
	generics []string
	calls    []parse.TypeExpr
}

func annotate(src *Source) {
	if !strings.Contains(src.Text, "@") {
		return
	}
	a := &annotator{src: src, info: src.Types.Info}
	offset := 0
	b := &block{}
	line := 0
	for text := range strings.Lines(src.Text) {
		line++
		trimmed := strings.TrimLeft(text, " \t")
		start := offset + len(text) - len(trimmed)
		offset += len(text)
		if strings.HasPrefix(trimmed, "--") && !strings.HasPrefix(trimmed, "--[") {
			if tag, at, ok := commentTag(trimmed); ok {
				a.tag(b, tag, start+at)
			}
			continue
		}
		if strings.TrimSpace(trimmed) != "" {
			a.attach(b, line)
			// (after code: `local x = {} ---@type T`)
			for _, mark := range []string{"---@type ", "--- @type ", "---@cast ", "--- @cast ", "---@module ", "--- @module "} {
				if i := strings.Index(text, mark); i > 0 {
					trailing := &block{}
					tag, at, _ := commentTag(text[i:])
					a.tag(trailing, tag, start-(len(text)-len(trimmed))+i+at)
					a.attach(trailing, line)
				}
			}
		}
		b = &block{}
	}
}

// commentTag returns the text of a comment from its tag on, `@param x T` (or
// `| T` for an alias), and where that starts.
func commentTag(comment string) (tag string, at int, ok bool) {
	rest, ok := strings.CutPrefix(comment, "---")
	if !ok {
		return "", 0, false
	}
	tag = strings.TrimLeft(rest, " \t")
	if after, isOption := strings.CutPrefix(tag, "|"); isOption {
		// (`--- |vim.split()|` is a link)
		if rest != tag && !strings.HasPrefix(after, " ") && !strings.HasPrefix(after, "'") && !strings.HasPrefix(after, "\"") {
			return "", 0, false
		}
	} else if !strings.HasPrefix(tag, "@") {
		return "", 0, false
	}
	return strings.TrimRight(tag, "\r\n"), len(comment) - len(tag), true
}

func (a *annotator) tag(b *block, tag string, offset int) {
	p := &commentType{s: tag, offset: offset, onVars: func(names []string) {
		a.src.Types.Spans = append(a.src.Types.Spans, parse.TypeSpan{Params: names})
	}, onName: func(name string, start, end int) {
		a.typeName(name, offset+start, offset+end, false)
	}}
	if b.class != nil {
		p.self = b.class.name
	}
	if tag[0] == '|' {
		if b.alias != nil {
			p.i++
			p.accept(">") // (`---|>` is the default)
			p.accept("+")
			if t := p.typ(false); t != nil {
				b.alias.Types = append(b.alias.Types, t)
			}
		}
		return
	}
	p.i = 1
	kind := p.word()
	if kind != "class" && kind != "alias" && kind != "enum" && p.is("(") { // (`(exact)`)
		return
	}
	switch kind {
	case "class", "alias", "enum":
		if p.accept("(") {
			p.word()
			p.accept(")")
		}
		p.space()
		start := p.i
		name := p.word()
		if name == "" {
			return
		}
		span := parse.TypeSpan{Start: offset, End: offset + len(tag), Name: name}
		a.typeName(name, offset+start, offset+p.i, true)
		span.Params = p.typeParams()
		switch kind {
		case "class":
			b.class = &luaClass{name: name}
			span.Type = b.class
			for p.accept(":") || p.accept(",") {
				if t := p.typ(true); t != nil {
					b.class.parents = append(b.class.parents, t)
				}
			}
		case "enum":
			b.enum = &luaEnum{name: name}
			span.Type = b.enum
		case "alias":
			b.alias = &parse.TypeUnion{}
			span.Type = b.alias
			if t := p.typ(false); t != nil {
				b.alias.Types = append(b.alias.Types, t)
			}
		}
		a.src.Types.Spans = append(a.src.Types.Spans, span)
		a.src.CommentTypes = append(a.src.CommentTypes, name)
	case "field":
		if b.class != nil {
			if field, ok := p.field(); ok {
				b.class.fields = append(b.class.fields, field)
			}
		}
	case "param":
		param := parse.TypeParam{}
		if p.accept("...") {
			param.IsVararg = true
		} else if param.Name = p.word(); param.Name == "" {
			return
		}
		optional := p.accept("?")
		if param.Type = p.typ(false); param.Type == nil {
			return
		}
		if optional {
			param.Type = optionalType(param.Type)
		}
		b.params = append(b.params, param)
	case "return":
		b.returns = append(b.returns, p.returnTypes()...)
	case "type":
		for t := p.typ(false); t != nil; t = p.typ(false) {
			b.types = append(b.types, t)
			if !p.accept(",") {
				break
			}
		}
	case "module":
		if name, ok := p.typ(false).(*parse.TypeLiteral); ok && name.IsString {
			b.types = append(b.types, &luaModule{name.Value})
		}
	case "generic":
		p.s = p.s[:p.i] + "<" + strings.TrimSpace(p.s[p.i:]) + ">"
		b.generics = append(b.generics, p.typeParams()...)
	case "overload":
		if t := p.typ(false); t != nil {
			b.calls = append(b.calls, t)
		}
	case "cast":
		name := p.word()
		if p.is("+") || p.is("-") {
			return
		}
		if t := p.typ(false); t != nil {
			a.cast(name, t, offset)
		}
	}
}

// field parses `name? T`, or `[K] V`, after `@field`.
func (p *commentType) field() (field parse.TypeField, ok bool) {
	if p.accept("[") {
		p.key(&field)
	} else {
		p.space()
		field.Start = p.i
		field.Name = p.word()
		switch field.Name {
		case "public", "private", "protected", "package":
			next := *p
			next.space()
			isKey := next.is("[")
			hasName := next.word() != "" && (next.accept("?") || true)
			next.space()
			if isKey || hasName && next.i < len(p.s) && !strings.ContainsRune("-#", rune(p.s[next.i])) {
				return p.field()
			}
		}
		if field.Name == "" {
			return field, false
		}
		field.Start += p.offset
		field.End = field.Start + len(field.Name)
	}
	optional := p.accept("?")
	if field.Type = p.typ(false); field.Type == nil {
		field.Type = anyType
	}
	if optional {
		field.Type = optionalType(field.Type)
	}
	return field, true
}

// returnTypes parses what's after `@return`: `T name description`, or
// `T name, U name`.
func (p *commentType) returnTypes() (types []parse.TypeParam) {
	for {
		t := parse.TypeParam{IsVararg: p.accept("...")}
		if t.Type = p.typ(false); t.Type == nil {
			if !t.IsVararg {
				return types
			}
			t.Type = anyType
		}
		t.IsVararg = p.i < len(p.s) && p.accept("...") || t.IsVararg
		types = append(types, t)
		old := p.i
		p.word()
		if !p.accept(",") {
			p.i = old
			return types
		}
		// (another type, or a sentence?)
		next := *p
		next.onName = nil
		next.typ(false)
		next.word()
		if next.space(); next.i < len(p.s) && !strings.ContainsRune(",#-", rune(p.s[next.i])) {
			p.i = old
			return types
		}
	}
}

func (a *annotator) typeName(name string, start, end int, isDecl bool) {
	if isCursor(name) {
		module := ""
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			module = name[:i]
		}
		a.info.Cursor = &parse.Cursor{Kind: parse.CursorType, Module: module}
	}
	a.info.TypeNames = append(a.info.TypeNames, parse.TypeNameRef{Name: name, Start: start, End: end, IsDecl: isDecl, IsComment: true})
}

// lineIndex finds the (1-based) line of an offset, and the other way around.
type lineIndex []int

func newLineIndex(text string) lineIndex {
	starts := lineIndex{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func (l lineIndex) line(offset int) int {
	i, found := slices.BinarySearch(l, offset)
	if found {
		return i + 1
	}
	return i
}
