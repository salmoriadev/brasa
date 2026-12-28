package mutation

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"

	"github.com/salmoriadev/brasa/internal/verify"
)

// mutant is one mistake in one file.
type mutant struct {
	verify.Mutant
	offset  int
	content []byte // the whole mutated file
}

// swaps has the operator that replaces each one.
var swaps = map[token.Token]token.Token{
	token.EQL: token.NEQ, token.NEQ: token.EQL,
	token.LSS: token.LEQ, token.LEQ: token.LSS,
	token.GTR: token.GEQ, token.GEQ: token.GTR,
	token.LAND: token.LOR, token.LOR: token.LAND,
	token.ADD: token.SUB, token.SUB: token.ADD,
	token.MUL: token.QUO, token.QUO: token.MUL, token.REM: token.MUL,
}

// mutate returns the mutants of one file, in order of position. Every node that
// is replaced is entirely inside the changed lines. Descriptions never quote the
// source, which is untrusted and could end up in the text of a pull request.
func mutate(name string, src []byte, changed []int) ([]mutant, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	tokens := fset.File(file.FileStart)
	lines := map[int]bool{}
	for _, l := range changed {
		lines[l] = true
	}

	var mutants []mutant
	// replace puts before and after around the source from pos to end, which is
	// dropped unless keep is set.
	replace := func(pos, end token.Pos, before string, keep bool, after, description string) {
		// PositionFor ignores //line comments, which could point elsewhere.
		first, last := tokens.PositionFor(pos, false), tokens.PositionFor(end, false)
		for l := first.Line; l <= last.Line; l++ {
			if !lines[l] {
				return
			}
		}
		content := slices.Clone(src[:first.Offset])
		content = append(content, before...)
		if keep {
			content = append(content, src[first.Offset:last.Offset]...)
		}
		content = append(content, after...)
		content = append(content, src[last.Offset:]...)
		mutants = append(mutants, mutant{
			Mutant:  verify.Mutant{File: name, Line: first.Line, Description: description},
			offset:  first.Offset,
			content: content,
		})
	}
	// Conditions and statements stay in the source, so that a mutant does not
	// fail to compile because of an unused variable or import.
	never := func(cond ast.Expr) {
		replace(cond.Pos(), cond.End(), "(", true, ") && false", "condition is always false")
	}
	remove := func(list []ast.Stmt) {
		for _, s := range list {
			if removable(s) {
				replace(s.Pos(), s.End(), "if false { ", true, " }", "statement removed")
			}
		}
	}
	tags := map[*ast.BasicLit]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.Field:
			tags[n.Tag] = true
		case *ast.BlockStmt:
			remove(n.List)
		case *ast.CaseClause:
			remove(n.Body)
		case *ast.CommClause:
			remove(n.Body)
		case *ast.IfStmt:
			never(n.Cond)
			replace(n.Cond.Pos(), n.Cond.End(), "(", true, ") || true", "condition is always true")
		case *ast.ForStmt:
			if n.Cond != nil {
				never(n.Cond)
			}
		case *ast.BinaryExpr:
			swap, ok := swaps[n.Op]
			// Text can only be added, so the mutant would never compile.
			if ok && !isText(n.X) && !isText(n.Y) || ok && n.Op != token.ADD {
				end := n.OpPos + token.Pos(len(n.Op.String()))
				replace(n.OpPos, end, swap.String(), false, "", fmt.Sprintf("%s replaced with %s", n.Op, swap))
			}
		case *ast.BasicLit:
			if text, err := strconv.Unquote(n.Value); n.Kind == token.STRING && err == nil && text != "" && !tags[n] {
				replace(n.Pos(), n.End(), `""`, false, "", "string literal emptied")
			}
		}
		return true
	})
	slices.SortStableFunc(mutants, func(a, b mutant) int {
		return cmp.Or(cmp.Compare(a.offset, b.offset), cmp.Compare(a.Description, b.Description))
	})
	return mutants, nil
}

// removable says whether a statement is a call or an assignment that can have an
// effect.
func removable(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.ExprStmt:
		call, ok := s.X.(*ast.CallExpr)
		if !ok {
			return false
		}
		method, ok := call.Fun.(*ast.SelectorExpr)
		return !ok || method.Sel.Name != "Grow"
	case *ast.IncDecStmt:
		return true
	case *ast.AssignStmt:
		return s.Tok != token.DEFINE && slices.ContainsFunc(s.Lhs, func(e ast.Expr) bool {
			name, ok := e.(*ast.Ident)
			return !ok || name.Name != "_"
		})
	}
	return false
}

// isText says whether an expression is made of string literals.
func isText(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Kind == token.STRING
	case *ast.ParenExpr:
		return isText(e.X)
	case *ast.BinaryExpr:
		return isText(e.X) || isText(e.Y)
	}
	return false
}

// pick keeps at most limit mutants, at regular intervals.
func pick(mutants []mutant, limit int) []mutant {
	if len(mutants) <= limit {
		return mutants
	}
	picked := make([]mutant, limit)
	for i := range picked {
		picked[i] = mutants[i*len(mutants)/limit]
	}
	return picked
}
