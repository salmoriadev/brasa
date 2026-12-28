package propose

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/salmoriadev/brasa/internal/finding"
)

// fixConcat turns a string that grows in a loop into a strings.Builder.
//
// Every read of the variable becomes a call to String, which does not copy, so
// the order of reads and writes stays the same.
func fixConcat(t *target, f finding.Finding) (string, []string, error) {
	pkg, info := t.check()
	if pkg == nil {
		return "", nil, unsupported("the package cannot be resolved")
	}
	c := &concat{target: t, info: info, parent: map[ast.Node]ast.Node{}}
	var stack []ast.Node
	ast.Inspect(t.fn.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		if len(stack) > 0 {
			c.parent[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
	object, err := c.choose(f.Line)
	if err != nil {
		return "", nil, err
	}
	edits, declared, err := c.rewrite(object)
	if err != nil {
		return "", nil, err
	}

	// "strings" must mean the package where the variable is declared.
	name, imports := "strings", []string{"strings"}
	for _, i := range t.file.Imports {
		if importPath(i) == "strings" {
			imports = nil
			if i.Name != nil {
				name = i.Name.Name
			}
		}
	}
	_, found := pkg.Scope().Innermost(declared).LookupParent(name, declared)
	if imported, ok := found.(*types.PkgName); found != nil && (!ok || imported.Imported().Path() != "strings") ||
		found == nil && imports == nil {
		return "", nil, unsupported("the name %s is not the package strings in the function", name)
	}
	for i := range edits {
		edits[i].text = strings.Replace(edits[i].text, builderType, name+".Builder", 1)
	}
	return applyEdits(t.src, 0, len(t.src), edits), imports, nil
}

// builderType holds the place of the type until the name of the package is known.
// It cannot be in Go code.
const builderType = "\x00builder"

type concat struct {
	*target
	info   *types.Info
	parent map[ast.Node]ast.Node
}

// choose finds the string that grows in a loop. With more than one, the line of
// the finding decides.
func (c *concat) choose(line int64) (types.Object, error) {
	var all, onLine []types.Object
	ast.Inspect(c.fn.Body, func(n ast.Node) bool {
		s, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		object, _ := c.grows(s)
		if object == nil || !c.inLoop(s, object) {
			return true
		}
		if !slices.Contains(all, object) {
			all = append(all, object)
		}
		if c.line(s.Pos()) <= line && line <= c.line(s.End()) && !slices.Contains(onLine, object) {
			onLine = append(onLine, object)
		}
		return true
	})
	switch {
	case len(all) == 1:
		return all[0], nil
	case len(onLine) == 1:
		return onLine[0], nil
	case len(all) == 0:
		return nil, unsupported("no local string grows in a loop")
	}
	return nil, unsupported("%d strings grow in loops and the line does not tell which one", len(all))
}

// grows recognizes s += x and s = s + x, and returns what is added to s.
func (c *concat) grows(s *ast.AssignStmt) (types.Object, []ast.Expr) {
	if len(s.Lhs) != 1 || len(s.Rhs) != 1 {
		return nil, nil
	}
	id, ok := s.Lhs[0].(*ast.Ident)
	if !ok {
		return nil, nil
	}
	object, ok := c.info.Uses[id].(*types.Var)
	if !ok || !types.Identical(object.Type(), types.Typ[types.String]) {
		return nil, nil
	}
	switch s.Tok {
	case token.ADD_ASSIGN:
		return object, c.operands(s.Rhs[0])
	case token.ASSIGN:
		if added := c.addedTo(s.Rhs[0], object); added != nil {
			return object, added
		}
	}
	return nil, nil
}

// operands splits a + b + c. A constant stays whole.
func (c *concat) operands(e ast.Expr) []ast.Expr {
	b, ok := ast.Unparen(e).(*ast.BinaryExpr)
	if !ok || b.Op != token.ADD || c.info.Types[e].Value != nil {
		return []ast.Expr{e}
	}
	return append(c.operands(b.X), c.operands(b.Y)...)
}

// addedTo returns b and c when e is object + b + c, or nil.
func (c *concat) addedTo(e ast.Expr, object types.Object) []ast.Expr {
	all := c.operands(e)
	id, ok := ast.Unparen(all[0]).(*ast.Ident)
	if !ok || c.info.Uses[id] != object || len(all) < 2 {
		return nil
	}
	return all[1:]
}

// inLoop reports whether s runs many times for each declaration of object.
func (c *concat) inLoop(s ast.Node, object types.Object) bool {
	for child, n := s, c.parent[s]; n != nil; child, n = n, c.parent[n] {
		if n.Pos() <= object.Pos() {
			return false // the variable is new in each iteration
		}
		switch loop := n.(type) {
		case *ast.ForStmt:
			if child == loop.Body {
				return true
			}
		case *ast.RangeStmt:
			if child == loop.Body {
				return true
			}
		case *ast.FuncLit:
			return false
		}
	}
	return false
}

// closure returns the function literal around a node, or nil.
func (c *concat) closure(n ast.Node) ast.Node {
	for n = c.parent[n]; n != nil; n = c.parent[n] {
		if _, ok := n.(*ast.FuncLit); ok {
			return n
		}
	}
	return nil
}

// inBlock reports whether a statement can become more than one.
func (c *concat) inBlock(s ast.Node) bool {
	switch p := c.parent[s].(type) {
	case *ast.BlockStmt:
		return true
	case *ast.CaseClause:
		return true
	case *ast.CommClause:
		return p.Comm != s
	}
	return false
}

// rewrite returns the edits that make object a builder, and where it is declared.
func (c *concat) rewrite(object types.Object) ([]edit, token.Pos, error) {
	var declaration ast.Stmt
	var initial ast.Expr
	var reads []edit
	var reading []*ast.Ident
	statements := map[ast.Stmt][]ast.Expr{} // what each statement writes
	written := map[*ast.Ident]bool{}        // uses that are not reads
	var failure error
	fail := func(why string) { failure = unsupported("%s", why) }

	ast.Inspect(c.fn.Body, func(n ast.Node) bool {
		if failure != nil {
			return false
		}
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, left := range n.Lhs {
				id, ok := ast.Unparen(left).(*ast.Ident)
				if !ok {
					continue
				}
				if c.info.Defs[id] == object {
					if len(n.Lhs) != 1 || !c.inBlock(n) {
						fail("the string is not declared alone")
						return false
					}
					declaration, initial = n, n.Rhs[0]
				}
				if c.info.Uses[id] != object {
					continue
				}
				grown, added := c.grows(n)
				if grown != object || !c.inBlock(n) {
					fail("the string is also assigned in another way")
					return false
				}
				statements[n] = added
				written[n.Lhs[i].(*ast.Ident)] = true
				if n.Tok == token.ASSIGN {
					written[leftmost(n.Rhs[0])] = true
				}
			}
		case *ast.DeclStmt:
			g, ok := n.Decl.(*ast.GenDecl)
			if !ok || g.Tok != token.VAR {
				return true
			}
			for _, s := range g.Specs {
				v := s.(*ast.ValueSpec)
				if !slices.ContainsFunc(v.Names, func(id *ast.Ident) bool { return c.info.Defs[id] == object }) {
					continue
				}
				if len(g.Specs) != 1 || len(v.Names) != 1 || !c.inBlock(n) {
					fail("the string is not declared alone")
					return false
				}
				declaration = n
				if len(v.Values) == 1 {
					initial = v.Values[0]
				}
			}
		case *ast.ReturnStmt:
			// return s + x would copy s once more.
			if len(n.Results) == 1 && c.inBlock(n) && c.closure(n) == nil {
				if added := c.addedTo(n.Results[0], object); added != nil && !c.uses(added, object) {
					statements[n] = added
					written[leftmost(n.Results[0])] = true
				}
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{n.Key, n.Value} {
				if id, ok := e.(*ast.Ident); ok && c.info.Uses[id] == object {
					fail("the string is also assigned by a range")
				}
			}
		case *ast.UnaryExpr:
			if id, ok := ast.Unparen(n.X).(*ast.Ident); ok && n.Op == token.AND && c.info.Uses[id] == object {
				fail("the address of the string is taken")
			}
		case *ast.Ident:
			if c.info.Uses[n] == object {
				reading = append(reading, n)
			}
		}
		return failure == nil
	})
	if failure != nil {
		return nil, 0, failure
	}
	if declaration == nil {
		return nil, 0, unsupported("the string is a parameter or a result")
	}
	for _, id := range reading {
		if c.closure(id) != c.closure(declaration) {
			return nil, 0, unsupported("a closure uses the string")
		}
		if !written[id] {
			end := c.offset(id.End())
			reads = append(reads, edit{end, end, ".String()"})
		}
	}

	name := object.Name()
	text := func(n ast.Node) string {
		return applyEdits(c.src, c.offset(n.Pos()), c.offset(n.End()), reads)
	}
	var edits []edit
	replace := func(s ast.Stmt, lines []string) {
		start, end := c.offset(s.Pos()), c.offset(s.End())
		lineStart := strings.LastIndexByte(string(c.src[:start]), '\n') + 1
		indent := string(c.src[lineStart:start])
		if strings.TrimSpace(indent) != "" {
			indent = ""
		}
		edits = append(edits, edit{start, end, strings.Join(lines, "\n"+indent)})
	}
	write := func(e ast.Expr) string { return name + ".WriteString(" + text(e) + ")" }

	lines := []string{"var " + name + " " + builderType}
	if initial != nil {
		if v := c.info.Types[initial].Value; v == nil || v.Kind() != constant.String || constant.StringVal(v) != "" {
			lines = append(lines, write(initial))
		}
	}
	if c.commented(declaration) {
		return nil, 0, unsupported("there is a comment inside the declaration of the string")
	}
	replace(declaration, lines)
	for s, added := range statements {
		if c.commented(s) {
			return nil, 0, unsupported("there is a comment inside a concatenation")
		}
		var lines []string
		if c.uses(added, object) {
			// The value of s must be read before any part is written.
			parts := make([]string, len(added))
			for i, e := range added {
				parts[i] = text(e)
			}
			lines = []string{name + ".WriteString(" + strings.Join(parts, " + ") + ")"}
		} else {
			for _, e := range added {
				lines = append(lines, write(e))
			}
		}
		if _, ok := s.(*ast.ReturnStmt); ok {
			lines = append(lines, "return "+name+".String()")
		}
		replace(s, lines)
	}
	for _, r := range reads {
		if !slices.ContainsFunc(edits, func(e edit) bool { return e.start <= r.start && r.end <= e.end }) {
			edits = append(edits, r)
		}
	}
	return edits, declaration.Pos(), nil
}

// leftmost returns the first operand of a sum, when it is a name.
func leftmost(e ast.Expr) *ast.Ident {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.BinaryExpr:
			e = x.X
		case *ast.Ident:
			return x
		default:
			return nil
		}
	}
}

func (c *concat) uses(list []ast.Expr, object types.Object) bool {
	found := false
	for _, e := range list {
		ast.Inspect(e, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && c.info.Uses[id] == object {
				found = true
			}
			return true
		})
	}
	return found
}

func (c *concat) commented(n ast.Node) bool {
	return slices.ContainsFunc(c.file.Comments, func(g *ast.CommentGroup) bool {
		return n.Pos() <= g.Pos() && g.Pos() < n.End()
	})
}
