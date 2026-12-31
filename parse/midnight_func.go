// Midnight parser: returns and functions (see midnight_parser.go).

package parse

import (
	"github.com/taybart/midnight/ast"
)

/* Returns {{{ */

// returnList parses the values of `return` (and arrow function expression
// bodies), where `(a, b)` returns multiple values.
func (p *midnightParser) returnList() []ast.Expr {
	if !p.is("(") {
		return p.expressionList()
	}

	_, limitIndex := p.lookPastSurround(p.index)
	if p.isArrowAfter(limitIndex) {
		return []ast.Expr{p.arrowFunction()}
	}

	for i := p.index + 1; i < limitIndex; {
		token := p.tokens[i]
		if _, ok := midnightSurroundEnds[token.Value]; ok && token.Type == midnightSymbol {
			_, i = p.lookPastSurround(i)
		} else if token.Type == midnightSymbol && token.Value == "," {
			exprs := []ast.Expr{}
			p.surroundList("(", ")", false, func() {
				exprs = append(exprs, p.expression(1))
			})
			return exprs
		} else {
			i++
		}
	}

	return []ast.Expr{p.expression(1)}
}

func (p *midnightParser) returnStmt() ast.Stmt {
	line := p.cur.Line
	if p.isModuleReturnBlock {
		p.moduleReturnLine = line
	}

	p.consume() // return
	exprs := []ast.Expr{}

	if p.blockDepth == 1 {
		if p.cur.Type != midnightEOF {
			exprs = p.returnList()
		}
		if p.cur.Type != midnightEOF {
			p.throw(p.cur.Line, "expected '<eof>', got '%s'", p.cur.Value)
		}
	} else {
		if !p.is("}") {
			exprs = p.returnList()
		}
		if !p.is("}") {
			p.throw(p.cur.Line, "expected '}', got '%s'", p.cur.Value)
		}
	}

	p.recordReturn(exprs)
	if stmt := p.returnCond(exprs, line); stmt != nil {
		return stmt
	}
	return midnightLine(&ast.ReturnStmt{Exprs: exprs}, line)
}

/* }}} */

/* Functions {{{ */

// parameters parses a parameter list into the function scope (which must
// already be pushed). Returns statements to prepend to the function body for
// defaults / destructures.
func (p *midnightParser) parameters() (*ast.ParList, []ast.Stmt) {
	parList := &ast.ParList{Names: []string{}}
	prelude := []ast.Stmt{}
	p.isVarargs = false // (`...` in a default isn't the enclosing function's)

	p.surroundList("(", ")", true, func() {
		line := p.cur.Line

		if p.branch("...") {
			parList.HasVargs = true
			p.fn.IsVararg = true
			first := p.declCount()

			if p.cur.Type == midnightWord {
				name := p.name()
				p.declareAt(name, midnightScopeLocal, p.lastName)
				varargs := midnightLine(&ast.TableExpr{Fields: []*ast.Field{{Value: midnightLine(&ast.Comma3Expr{}, line)}}}, line)
				prelude = append(prelude, midnightLocal([]string{name}, []ast.Expr{varargs}, line))
			}
			p.fn.VarargType = p.annotation()
			p.recordDecl(infoDecl{first: first, last: p.declCount()}, DeclInfo{Kind: DeclParam, Func: p.fn, Index: -1})

			p.branch(",")
			if !p.is(")") {
				p.throw(p.cur.Line, "expected ')' got '%s'", p.cur.Value)
			}
			return
		}

		first := p.declCount()
		param := ParamInfo{}
		name, destructure := p.variable(midnightScopeLocal)
		if destructure != nil {
			name = destructure.tmpName
			destructure.declareAll(p, midnightScopeLocal)
		} else {
			param.Name = name
			p.declareAt(name, midnightScopeLocal, p.lastName)
		}

		parList.Names = append(parList.Names, name)
		param.Type = p.annotation()
		p.recordDecl(infoDecl{first, p.declCount(), destructure, param.Type}, DeclInfo{Kind: DeclParam, Func: p.fn, Index: len(p.fn.Params)})

		if p.branch("=") {
			param.Default = p.expression(1)
			prelude = append(prelude, p.defaultValue(midnightIdent(name, line), param.Default, line))
		}
		p.fn.Params = append(p.fn.Params, param)

		if destructure != nil {
			prelude = append(prelude, midnightLocal(destructure.names, nil, line))
			prelude = append(prelude, destructure.stmts...)
		}
	})

	return parList, prelude
}

// functionBlock parses `{ ... }` as a function body.
func (p *midnightParser) functionBlock() ([]ast.Stmt, int) {
	oldIsModuleReturnBlock, oldLoop := p.isModuleReturnBlock, p.loop
	p.isModuleReturnBlock, p.loop = false, nil

	p.expect("{")
	stmts := p.block()
	lastLine := p.cur.Line
	p.expect("}")

	p.isModuleReturnBlock, p.loop = oldIsModuleReturnBlock, oldLoop
	return stmts, lastLine
}

func (p *midnightParser) arrowFunction() ast.Expr {
	line := p.cur.Line
	oldIsVarargs := p.isVarargs
	table := p.table

	defer p.functionBounds()()

	var parList *ast.ParList
	var prelude []ast.Stmt

	if p.is("(") {
		parList, prelude = p.parameters()
		p.returnAnnotation(true)
		p.isVarargs = parList.HasVargs
	} else {
		p.isVarargs = false
		parList = &ast.ParList{Names: []string{}}

		first := p.declCount()
		name, destructure := p.variable(midnightScopeLocal)
		if destructure != nil {
			parList.Names = append(parList.Names, destructure.tmpName)
			destructure.declareAll(p, midnightScopeLocal)
			prelude = append(prelude, midnightLocal(destructure.names, nil, line))
			prelude = append(prelude, destructure.stmts...)
		} else {
			p.declareAt(name, midnightScopeLocal, p.lastName)
			parList.Names = append(parList.Names, name)
		}
		p.recordDecl(infoDecl{first: first, last: p.declCount(), destructure: destructure}, DeclInfo{Kind: DeclParam, Func: p.fn})
		p.fn.Params = append(p.fn.Params, ParamInfo{Name: name})
	}

	fatArrow := false
	switch {
	case p.branch("->"):
	case p.branch("=>"):
		fatArrow = true
		p.self, p.fn.HasSelf = nil, true
		if table != nil {
			p.self = &SelfInfo{Table: table}
		}
		parList.Names = append([]string{"self"}, parList.Names...)
	case p.cur.Type == midnightEOF:
		p.throwEOF("unexpected eof (expected '->' or '=>')")
	default:
		p.throw(p.cur.Line, "unexpected token '%s' (expected '->' or '=>')", p.cur.Value)
	}

	var body []ast.Stmt
	lastLine := line

	if p.is("{") {
		body, lastLine = p.functionBlock()
	} else {
		returnLine := p.cur.Line
		exprs := []ast.Expr{}
		if p.is("(") {
			exprs = p.returnList()
		} else {
			exprs = append(exprs, p.expression(1))
		}
		p.recordReturn(exprs)
		if stmt := p.returnCond(exprs, returnLine); stmt != nil {
			body = []ast.Stmt{stmt}
		} else {
			body = []ast.Stmt{midnightLine(&ast.ReturnStmt{Exprs: exprs}, returnLine)}
		}
		lastLine = p.prevLine()
	}

	p.isVarargs = oldIsVarargs

	fn := &ast.FunctionExpr{ParList: parList, Stmts: append(prelude, body...), FatArrow: fatArrow}
	fn.SetLine(line)
	fn.SetLastLine(lastLine)
	p.recordFunc(fn)
	return fn
}

// functionBody parses the parameters and body of a function declaration. self is
// what `self` is in it, or nil.
func (p *midnightParser) functionBody(line int, self *SelfInfo) *ast.FunctionExpr {
	oldIsVarargs := p.isVarargs

	defer p.functionBounds()()
	if self != nil {
		p.self, p.fn.HasSelf = self, true
	}

	p.typeParams()
	parList, prelude := p.parameters()
	p.returnAnnotation(false)
	p.isVarargs = parList.HasVargs
	body, lastLine := p.functionBlock()
	p.isVarargs = oldIsVarargs

	fn := &ast.FunctionExpr{ParList: parList, Stmts: append(prelude, body...)}
	fn.SetLine(line)
	fn.SetLastLine(lastLine)
	p.recordFunc(fn)
	return fn
}

func (p *midnightParser) functionDeclaration(scope string) ast.Stmt {
	line := p.cur.Line
	p.consume() // function

	baseName := p.name()
	baseTok := p.lastName

	if scope != "" && (p.is(".") || p.is(":")) {
		// Lua does not allow scope for table values (ex. `local function a.b()`)
		p.throw(p.cur.Line, "cannot use scopes for table values")
	}

	if scope == midnightScopeLocal {
		p.declareAt(baseName, scope, baseTok)
		id := p.declCount() - 1
		fn := p.functionBody(line, nil)
		p.recordDecl(infoDecl{first: id, last: id + 1}, DeclInfo{Values: []ast.Expr{fn}})
		return midnightLocal([]string{baseName}, []ast.Expr{fn}, line)
	}

	var signature ast.Expr
	decl := -1
	if scope != "" {
		p.declareAt(baseName, scope, baseTok)
		decl = p.declCount() - 1
		signature = p.target(baseName, scope, line)
	} else {
		if !p.is(".") && !p.is(":") {
			p.checkAssignable(baseName, false, line) // (`function x()` assigns x)
		}
		p.ref(baseName, baseTok, 0)
		signature = p.resolve(baseName, line)
		p.recordName(signature, baseName)
	}

	field := func(isMethod bool) (expr, object ast.Expr, name string) {
		object = signature
		name = p.fieldName(object, isMethod)
		expr = midnightAttr(object, midnightString(name, line), line)
		p.recordField(expr, object, name)
		return expr, object, name
	}
	for p.branch(".") {
		signature, _, _ = field(false)
	}

	name := &ast.FuncName{Func: signature}
	target := signature
	var self *SelfInfo
	if p.branch(":") {
		expr, receiver, method := field(true)
		name = &ast.FuncName{Receiver: receiver, Method: method}
		target, self = expr, &SelfInfo{Receiver: receiver}
	}

	fn := p.functionBody(line, self)
	if decl >= 0 {
		p.recordDecl(infoDecl{first: decl, last: decl + 1}, DeclInfo{Values: []ast.Expr{fn}})
	} else {
		p.recordAssign(target, []ast.Expr{fn}, 0)
	}
	return midnightLine(&ast.FuncDefStmt{Name: name, Func: fn}, line)
}

/* }}} */
