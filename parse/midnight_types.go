// Midnight parser: type annotations (see midnight_parser.go).
//
//	local x: number? = f()
//	function find<T>(list: T[], ...: any): (T?, string) { ... }
//	type Handler = (req: Request) -> Response
//	local cfg = json.decode(s) as Config
//
// Types are erased: they're parsed, collected if asked to (see Types), and never
// reach the AST, so a file compiles to the same thing with and without them.

package parse

import (
	"slices"

	"github.com/taybart/midnight/ast"
)

// Types collects the type syntax in a Midnight file, in source order (for
// tooling, ex. the formatter). Set MidnightOptions.Types to collect it.
type Types struct {
	Spans []TypeSpan
	// Set when MidnightOptions.Symbols is too (see midnight_info.go).
	Info *Info
}

// TypeSpan is a piece of type syntax, at text[Start:End] (byte offsets):
//
//   - an annotation, `: T` (of a variable, parameter, field, or what a function
//     returns), or a cast, `as T`. Only Type is set.
//   - a function's type parameters, `<T, U>`. Only Params is set.
//   - a declaration, `type Name<T> = ...`. Name and Type are set, and Params if
//     it has any.
type TypeSpan struct {
	Start, End int
	Name       string
	Params     []string
	Type       TypeExpr
}

func (p *midnightParser) recordType(span TypeSpan) {
	if p.types == nil {
		return
	}
	span.End = p.tokens[p.index-1].End
	if token := p.tokens[p.index]; token.Value != p.cur.Value {
		span.End = token.End - len(p.cur.Value) // (a split token, see closeAngle)
	}
	// (a catch block can be parsed twice, see catchValue)
	spans := p.types.Spans
	for len(spans) > 0 && spans[len(spans)-1].Start >= span.Start {
		spans = spans[:len(spans)-1]
	}
	p.types.Spans = append(spans, span)
}

// typeStart returns the byte offset of the current token, a word or symbol.
func (p *midnightParser) typeStart() int {
	start, _ := p.tokenSpan(p.index)
	return start
}

/* Where types go {{{ */

// annotation parses `: T`, or returns nil if there isn't one.
func (p *midnightParser) annotation() TypeExpr {
	if !p.is(":") {
		return nil
	}
	span := TypeSpan{Start: p.typeStart()}
	p.consume()
	span.Type = p.typeExpr()
	p.recordType(span)
	return span.Type
}

// returnAnnotation parses `: T` after a function's parameters, if there is one.
// For an arrow function, the first `->` outside of parentheses starts its body.
func (p *midnightParser) returnAnnotation(isArrowFunction bool) {
	if !p.is(":") {
		return
	}
	span := TypeSpan{Start: p.typeStart()}
	p.consume()
	span.Type = p.returnType(!isArrowFunction)
	p.fn.Return = span.Type
	p.fn.ReturnStart, p.fn.ReturnEnd = span.Start, p.tokens[p.index-1].End
	p.recordType(span)
}

// isArrowAfter checks for the arrow of an arrow function at index, after its
// parameters: `->`, or `: T ->`. Without the arrow it's something else, ex.
// `(obj):method()`.
func (p *midnightParser) isArrowAfter(index int) bool {
	if p.isArrow(index) {
		return true
	}
	if !isMidnightSyntax(p.tokens[index], ":") || !isMidnightSyntax(p.tokens[index-1], ")") {
		return false
	}
	oldIndex, oldCur := p.index, p.cur
	defer func() { p.index, p.cur = oldIndex, oldCur }()
	p.index, p.cur = index, p.tokens[index]
	if p.info != nil { // (they're recorded when it's parsed)
		names := len(p.info.TypeNames)
		defer func() { p.info.TypeNames = p.info.TypeNames[:names] }()
	}
	_, ok := p.attempt(func() ast.Expr {
		p.consume() // :
		p.returnType(false)
		return nil
	})
	return ok && p.isArrow(p.index)
}

// typeParams parses `<T, U>` after a function's name, if there is one.
func (p *midnightParser) typeParams() {
	if !p.is("<") {
		return
	}
	span := TypeSpan{Start: p.typeStart()}
	span.Params = p.typeParamList()
	p.fn.TypeParams = span.Params
	p.typeScope = append(slices.Clip(p.typeScope), span.Params...) // (until the function ends)
	p.recordType(span)
}

func (p *midnightParser) typeParamList() []string {
	names := []string{}
	p.expect("<")
	p.list(func() { names = append(names, p.newTypeName()) })
	p.closeAngle()
	return names
}

// isTypeDeclaration checks for `type Name =` or `type Name<`. `type` is a
// contextual keyword: it's the builtin function (or any name) everywhere else.
func (p *midnightParser) isTypeDeclaration() bool {
	if p.cur.Type != midnightWord || !p.is("type") {
		return false
	}
	next := p.tokens[p.index+1]
	if next.Type != midnightWord || next.Line != p.cur.Line {
		return false
	}
	after := p.tokens[p.index+2]
	return isMidnightSyntax(after, "=") || isMidnightSyntax(after, "<")
}

func (p *midnightParser) typeDeclaration() {
	span := TypeSpan{Start: p.typeStart()}
	p.consume() // type
	span.Name = p.newTypeName()
	if p.is("<") {
		span.Params = p.typeParamList()
	}
	p.expect("=")
	oldScope := p.typeScope
	p.typeScope = append(slices.Clip(p.typeScope), span.Params...)
	span.Type = p.typeExpr()
	p.typeScope = oldScope
	p.recordType(span)
}

// midnightAsPrec is the precedence of `as`: looser than arithmetic, tighter than
// comparisons (`a + b as number > 3` is `((a + b) as number) > 3`).
var midnightAsPrec = midnightBinops["=="].prec + 1

// isAs checks for `as T` after an expression. `as` is a contextual keyword: it's
// a name everywhere else, including on the line after the expression.
func (p *midnightParser) isAs() bool {
	if p.cur.Type != midnightWord || p.cur.Value != "as" || p.cur.Line != p.prevLine() {
		return false
	}
	next := p.tokens[p.index+1]
	if next.Line != p.cur.Line {
		return false
	}
	switch next.Type {
	case midnightWord:
		return !midnightKeywords[next.Value]
	case midnightNumber, midnightSingleQuote, midnightDoubleQuote:
		return true
	}
	return isMidnightSyntax(next, "(") || isMidnightSyntax(next, "{")
}

// cast parses `as T` after expr.
func (p *midnightParser) cast(expr ast.Expr) {
	span := TypeSpan{Start: p.typeStart()}
	p.consume() // as
	span.Type = p.typeExpr()
	p.recordType(span)
	if p.info != nil {
		p.info.Casts[expr] = span.Type
	}
}

/* }}} */

/* Types {{{ */

// typeExpr parses a type.
func (p *midnightParser) typeExpr() TypeExpr {
	line := p.cur.Line
	return p.notPack(p.returnType(true), line)
}

// returnType parses a type, or a list of them: `(A, B)`, or `()` for none. When
// arrow is false, a `->` after it isn't part of it.
func (p *midnightParser) returnType(arrow bool) TypeExpr {
	line := p.cur.Line
	p.branch("|") // (so each line of a long union can start with one)
	first := p.postfixType(arrow)
	if !p.is("|") {
		return first
	}
	union := &TypeUnion{Types: []TypeExpr{p.notPack(first, line)}}
	for p.branch("|") {
		line := p.cur.Line
		union.Types = append(union.Types, p.notPack(p.postfixType(arrow), line))
	}
	return union
}

func (p *midnightParser) notPack(t TypeExpr, line int) TypeExpr {
	if pack, ok := t.(*TypePack); ok {
		p.throw(line, "unexpected type list '%s' (it can only be what a function returns)", pack)
	}
	return t
}

// postfixType parses a type and any `?` and `[]` after it (on the same line).
func (p *midnightParser) postfixType(arrow bool) TypeExpr {
	line := p.cur.Line
	t := p.primaryType(arrow)
	for p.cur.Line == p.prevLine() {
		switch {
		case p.is("?"):
			p.consume()
			t = &TypeOptional{Type: p.notPack(t, line)}
		case p.is("[") && isMidnightSyntax(p.tokens[p.index+1], "]"):
			p.consume()
			p.consume()
			t = &TypeArray{Elem: p.notPack(t, line)}
		default:
			return t
		}
	}
	return t
}

func (p *midnightParser) primaryType(arrow bool) TypeExpr {
	switch p.cur.Type {
	case midnightEOF:
		p.throwEOF("unexpected eof (expected a type)")
	case midnightNumber:
		return &TypeLiteral{Value: p.consume()}
	case midnightSingleQuote, midnightDoubleQuote:
		return p.stringType()
	case midnightWord:
		if p.is("true") || p.is("false") {
			return &TypeLiteral{Value: p.consume()}
		}
		return p.namedType()
	}

	switch {
	case p.is("("):
		return p.parenType(arrow)
	case p.is("{"):
		return p.tableType()
	case p.is("-") && p.tokens[p.index+1].Type == midnightNumber:
		p.consume()
		return &TypeLiteral{Value: "-" + p.consume()}
	}
	p.throw(p.cur.Line, "unexpected token '%s' (expected a type)", p.cur.Value)
	return nil
}

func (p *midnightParser) stringType() TypeExpr {
	quote := p.cur.Type
	p.consume()
	t := &TypeLiteral{IsString: true}
	if p.cur.Type == midnightStringContent {
		t.Value = p.consume()
	}
	if p.cur.Type != quote {
		p.throw(p.cur.Line, "a string type can't have interpolation")
	}
	p.consume()
	return t
}

// typeWord parses a name in a type. (Not with name, which tracks the last
// variable parsed.)
func (p *midnightParser) typeWord() string {
	switch {
	case p.cur.Type == midnightEOF:
		p.throwEOF("unexpected eof (expected a name)")
	case p.cur.Type != midnightWord:
		p.throw(p.cur.Line, "unexpected token '%s' (expected a name)", p.cur.Value)
	case p.is("function"):
		p.throw(p.cur.Line, "unexpected keyword 'function' (a function type is ex. `(...: any) -> any`)")
	case midnightKeywords[p.cur.Value]:
		p.throw(p.cur.Line, "unexpected keyword '%s'", p.cur.Value)
	}
	return p.consume()
}

var midnightBuiltinTypes = map[string]bool{
	"nil": true, "boolean": true, "number": true, "string": true,
	"any": true, "unknown": true, "never": true, "true": true, "false": true,
}

// newTypeName parses the name of a type being declared.
func (p *midnightParser) newTypeName() string {
	line, start := p.cur.Line, p.typeStart()
	name := p.typeWord()
	if midnightBuiltinTypes[name] {
		p.throw(line, "cannot declare type '%s', it's builtin", name)
	}
	p.recordTypeName(name, start, true)
	return name
}

// namedType parses `Name`, `module.Name`, or `Name<T, U>`.
func (p *midnightParser) namedType() TypeExpr {
	line, start := p.cur.Line, p.typeStart()
	t := &TypeName{Name: p.typeWord()}
	for p.is(".") {
		p.consume()
		t.Name += "." + p.typeWord()
	}
	p.recordTypeName(t.Name, start, false)
	if p.is("<") && p.cur.Line == p.prevLine() {
		if midnightBuiltinTypes[t.Name] {
			p.throw(line, "type '%s' doesn't take parameters", t.Name)
		}
		name := 0 // (the types in `<>` are recorded after it)
		if p.info != nil {
			name = len(p.info.TypeNames) - 1
		}
		p.consume()
		p.list(func() { t.Args = append(t.Args, p.typeExpr()) })
		if p.info != nil {
			p.info.TypeNames[name].Args = len(t.Args)
		}
		p.closeAngle()
	}
	return t
}

// closeAngle parses a closing `>`, which can be the start of a longer token
// (ex. `>>` in `Map<string, List<T>>`): the rest of it is then the current one.
func (p *midnightParser) closeAngle() {
	if p.cur.Type == midnightSymbol && (p.cur.Value == ">>" || p.cur.Value == ">=") {
		p.cur.Value = p.cur.Value[1:]
		return
	}
	p.expect(">")
}

// parenType parses what starts with `(`: a function (`(a: T, U, ...: V) -> R`),
// a type in parentheses, or a list (see returnType).
func (p *midnightParser) parenType(arrow bool) TypeExpr {
	line := p.cur.Line
	params := []TypeParam{}
	named, comma := false, false

	p.expect("(")
	for !p.is(")") {
		param := TypeParam{}
		switch {
		case p.branch("..."):
			param.IsVararg = true
			p.expect(":")
		case p.cur.Type == midnightWord && isMidnightSyntax(p.tokens[p.index+1], ":"):
			param.Name = p.typeWord()
			named = true
			p.consume() // :
		}
		param.Type = p.typeExpr()
		params = append(params, param)
		if comma = p.branch(","); !comma {
			break
		}
		if param.IsVararg {
			p.throw(p.cur.Line, "'...' must be last")
		}
	}
	p.expect(")")

	switch {
	case arrow && p.branch("->"):
		return &TypeFunction{Params: params, Return: p.returnType(true)}
	case named && !arrow:
		p.throw(line, "a function type needs parentheses here, ex. `(a): ((b: T) -> U) -> ...`")
	case named:
		p.throw(p.cur.Line, "expected '->' after a function type's parameters, got '%s'", p.cur.Value)
	case len(params) == 1 && !params[0].IsVararg && !comma:
		return params[0].Type
	}
	return &TypePack{Types: params}
}

// tableType parses `{ name: T, [K]: V }`.
func (p *midnightParser) tableType() TypeExpr {
	t := &TypeTable{}
	p.expect("{")
	for !p.is("}") {
		field := TypeField{}
		if p.branch("[") {
			field.Key = p.typeExpr()
			p.expect("]")
		} else {
			line := p.cur.Line
			field.Start = p.typeStart()
			field.Name = p.typeWord()
			field.End = field.Start + len(field.Name)
			if p.is("}") || p.is(",") {
				p.throw(line, "field '%s' needs a type (a list is written `%s[]`)", field.Name, field.Name)
			}
		}
		p.expect(":")
		field.Type = p.typeExpr()
		t.Fields = append(t.Fields, field)
		if !p.branch(",") && !p.branch(";") {
			break
		}
	}
	p.expect("}")
	return t
}

/* }}} */
