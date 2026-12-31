package types

import "github.com/taybart/midnight/ast"

// walkExpr calls visit for e and the expressions in it, while it returns true.
func walkExpr(e ast.Expr, visit func(ast.Expr) bool) {
	if e == nil || !visit(e) {
		return
	}
	list := func(exprs ...ast.Expr) {
		for _, e := range exprs {
			walkExpr(e, visit)
		}
	}
	switch e := e.(type) {
	case *ast.AttrGetExpr:
		list(e.Object, e.Key)
	case *ast.TableExpr:
		for _, field := range e.Fields {
			list(field.Key, field.Value)
		}
	case *ast.FuncCallExpr:
		list(e.Func, e.Receiver)
		list(e.Args...)
	case *ast.LogicalOpExpr:
		list(e.Lhs, e.Rhs)
	case *ast.RelationalOpExpr:
		list(e.Lhs, e.Rhs)
	case *ast.StringConcatOpExpr:
		list(e.Lhs, e.Rhs)
	case *ast.ArithmeticOpExpr:
		list(e.Lhs, e.Rhs)
	case *ast.UnaryMinusOpExpr:
		list(e.Expr)
	case *ast.UnaryNotOpExpr:
		list(e.Expr)
	case *ast.UnaryLenOpExpr:
		list(e.Expr)
	}
}

// walkStmts calls visit for every statement in stmts, including in functions.
func walkStmts(stmts []ast.Stmt, visit func(ast.Stmt)) {
	exprs := func(list ...ast.Expr) {
		for _, e := range list {
			walkExpr(e, func(e ast.Expr) bool {
				if fn, ok := e.(*ast.FunctionExpr); ok {
					walkStmts(fn.Stmts, visit)
				}
				return true
			})
		}
	}
	for _, stmt := range stmts {
		visit(stmt)
		switch stmt := stmt.(type) {
		case *ast.AssignStmt:
			exprs(stmt.Lhs...)
			exprs(stmt.Rhs...)
		case *ast.LocalAssignStmt:
			exprs(stmt.Exprs...)
		case *ast.FuncCallStmt:
			exprs(stmt.Expr)
		case *ast.DoBlockStmt:
			walkStmts(stmt.Stmts, visit)
		case *ast.WhileStmt:
			exprs(stmt.Condition)
			walkStmts(stmt.Stmts, visit)
		case *ast.RepeatStmt:
			exprs(stmt.Condition)
			walkStmts(stmt.Stmts, visit)
		case *ast.IfStmt:
			exprs(stmt.Condition)
			walkStmts(stmt.Then, visit)
			walkStmts(stmt.Else, visit)
		case *ast.NumberForStmt:
			exprs(stmt.Init, stmt.Limit, stmt.Step)
			walkStmts(stmt.Stmts, visit)
		case *ast.GenericForStmt:
			exprs(stmt.Exprs...)
			walkStmts(stmt.Stmts, visit)
		case *ast.FuncDefStmt:
			exprs(stmt.Func)
		case *ast.ReturnStmt:
			exprs(stmt.Exprs...)
		}
	}
}
