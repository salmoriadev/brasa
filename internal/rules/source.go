package rules

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/salmoriadev/brasa/internal/profile"
)

// verdict is what the source says about a concatenation seen in a profile.
type verdict int

const (
	// notFound means the function is not in the source.
	notFound verdict = iota
	independent
	accumulating
)

// sourceTree reads the packages of a service on demand.
type sourceTree struct {
	fsys     fs.FS
	module   string
	packages map[string]map[string][]declaration
}

// declaration is one place where a symbol is declared. There may be many: init
// functions, and files for different platforms.
type declaration struct {
	file  string
	sites []site
}

// site is a string concatenation that is not a constant.
type site struct {
	first, last int64 // lines
	grows       bool
	// literal is true inside a function literal, which runs as a frame of its
	// own in the profile.
	literal bool
	// certain is false when the operands have types from other packages, which
	// are not loaded. It may then be a sum of numbers.
	certain bool
}

func newSourceTree(fsys fs.FS, module string) *sourceTree {
	return &sourceTree{fsys: fsys, module: module, packages: map[string]map[string][]declaration{}}
}

// check looks for the concatenation that a frame executed and returns the file
// where the function is declared.
//
// concatenated says that the profile proves that a string concatenation
// happened in the frame. Without that proof, only a line with a certain
// concatenation counts.
func (t *sourceTree) check(f profile.Frame, concatenated bool) (verdict, string) {
	name, ok := sourceFile(t.fsys, t.module, f)
	if !ok {
		return notFound, f.File
	}
	symbol := f.Symbol
	if strings.HasPrefix(symbol, "init.") {
		symbol = anyInit
	}
	declarations := t.load(path.Dir(name), f.Package == "main")[symbol]
	if same := inFile(declarations, name); len(same) > 0 {
		declarations = same
	}
	if len(declarations) == 0 {
		return notFound, f.File
	}

	var onLine []site
	anyGrowth := false
	for _, d := range declarations {
		for _, s := range d.sites {
			if s.literal != f.Closure() {
				continue
			}
			anyGrowth = anyGrowth || s.grows && s.certain
			if s.first <= f.Line && f.Line <= s.last && (s.certain || concatenated) {
				onLine = append(onLine, s)
			}
		}
	}
	result := independent
	switch {
	case len(onLine) > 0:
		// A concatenation may be an argument inside a larger one that spans
		// many lines. The smallest is the one on this line.
		smallest := onLine[0].last - onLine[0].first
		for _, s := range onLine {
			smallest = min(smallest, s.last-s.first)
		}
		for _, s := range onLine {
			if s.grows && s.last-s.first == smallest {
				result = accumulating
			}
		}
	case concatenated && anyGrowth:
		// The line does not match, so the source is not exactly the one that
		// was compiled, but the function does accumulate text in a loop.
		result = accumulating
	}
	return result, declarations[0].file
}

func inFile(declarations []declaration, name string) []declaration {
	var same []declaration
	for _, d := range declarations {
		if d.file == name {
			same = append(same, d)
		}
	}
	return same
}

// load parses a directory and returns its declarations by symbol, as they are
// named in a profile. Files that do not parse are ignored.
func (t *sourceTree) load(dir string, isMain bool) map[string][]declaration {
	key := dir + ":" + strconv.FormatBool(isMain)
	if known, ok := t.packages[key]; ok {
		return known
	}
	declarations := map[string][]declaration{}
	t.packages[key] = declarations

	entries, err := fs.ReadDir(t.fsys, dir)
	if err != nil {
		return declarations
	}
	fset := token.NewFileSet()
	names := map[*ast.File]string{}
	var files []*ast.File
	for _, entry := range entries {
		name := path.Join(dir, entry.Name())
		if entry.IsDir() || path.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := fs.ReadFile(t.fsys, name)
		if err != nil {
			continue
		}
		file, err := parser.ParseFile(fset, name, data, parser.SkipObjectResolution)
		if err != nil || (file.Name.Name == "main") != isMain {
			continue
		}
		names[file] = name
		files = append(files, file)
	}

	// Imports are not loaded, so there will be errors. What is known about the
	// types of this package is enough to tell most strings from numbers.
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	conf := types.Config{Importer: noImporter{}, Error: func(error) {}, FakeImportC: true}
	_, _ = conf.Check(dir, fset, files, info)

	for _, file := range files {
		for _, decl := range file.Decls {
			w := walker{fset: fset, info: info, sites: new([]site)}
			var symbols []string
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Body == nil {
					continue
				}
				ast.Walk(w, d.Body)
				symbols = []string{symbolOf(d)}
				if d.Recv == nil && d.Name.Name == "init" {
					symbols = []string{anyInit}
				}
			case *ast.GenDecl:
				// Closures in package variables belong to the implicit init,
				// or to "glob" in older versions of Go.
				ast.Walk(w, d)
				symbols = []string{"init", "glob"}
			}
			for _, symbol := range symbols {
				declarations[symbol] = append(declarations[symbol], declaration{file: names[file], sites: *w.sites})
			}
		}
	}
	return declarations
}

// anyInit groups every init function of a package. A profile numbers them in an
// order that depends on the build, so the file and the line tell them apart.
const anyInit = "init.N"

type noImporter struct{}

func (noImporter) Import(string) (*types.Package, error) {
	return nil, errors.New("imports are not loaded")
}

// symbolOf names a function as a normalized profile does: "F", "T.M" or
// "(*T).M", without type parameters.
func symbolOf(d *ast.FuncDecl) string {
	if d.Recv == nil || len(d.Recv.List) == 0 {
		return d.Name.Name
	}
	pointer := false
	expr := d.Recv.List[0].Type
	for {
		switch e := expr.(type) {
		case *ast.ParenExpr:
			expr = e.X
		case *ast.StarExpr:
			pointer = true
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.Ident:
			if pointer {
				return "(*" + e.Name + ")." + d.Name.Name
			}
			return e.Name + "." + d.Name.Name
		default:
			return d.Name.Name
		}
	}
}

// walker records concatenations, keeping track of the enclosing loop.
type walker struct {
	fset    *token.FileSet
	info    *types.Info
	loop    token.Pos // start of repeated declarations, or NoPos outside loops
	literal bool
	sites   *[]site
}

// Visit implements ast.Visitor.
func (w walker) Visit(n ast.Node) ast.Visitor {
	switch n := n.(type) {
	case *ast.FuncLit:
		// A literal created in a loop may run later, once or never. Only a
		// loop inside it counts.
		w.loop, w.literal = token.NoPos, true
	case *ast.ForStmt:
		if n.Init != nil {
			ast.Walk(w, n.Init) // runs once
		}
		w.loop = n.Body.Pos()
		if n.Cond != nil {
			ast.Walk(w, n.Cond)
		}
		if n.Post != nil {
			ast.Walk(w, n.Post)
		}
		ast.Walk(w, n.Body)
		return nil
	case *ast.RangeStmt:
		ast.Walk(w, n.X) // runs once
		w.loop = n.Pos()
		ast.Walk(w, n.Body)
		return nil
	case *ast.BinaryExpr:
		if n.Op == token.ADD {
			w.record(n, n, n.X, n.Y, false)
		}
	case *ast.AssignStmt:
		if n.Tok == token.ADD_ASSIGN {
			lhs, rhs := n.Lhs[0], n.Rhs[0]
			w.record(n, nil, lhs, rhs, w.persists(lhs))
			ast.Walk(w, lhs)
			w.walkOperands(rhs)
			return nil
		} else if n.Tok == token.ASSIGN && len(n.Lhs) == len(n.Rhs) {
			for i, lhs := range n.Lhs {
				ast.Walk(w, lhs)
				rhs := ast.Unparen(n.Rhs[i])
				if sum, ok := rhs.(*ast.BinaryExpr); ok && w.persists(lhs) && addsTo(sum, lhs) {
					w.record(sum, sum, sum.X, sum.Y, true)
					w.walkOperands(sum)
				} else {
					ast.Walk(w, rhs)
				}
			}
			return nil
		}
	}
	return w
}

// A chain of additions has one site spanning all its lines. Recording its
// partial sums would hide that site when check selects the smallest span.
// Resume normal traversal at each operand so arguments and keys keep their
// own independent sites.
func (w walker) walkOperands(e ast.Expr) {
	if sum, ok := ast.Unparen(e).(*ast.BinaryExpr); ok && sum.Op == token.ADD {
		w.walkOperands(sum.X)
		w.walkOperands(sum.Y)
		return
	}
	ast.Walk(w, e)
}

// A local declared anew on every iteration cannot carry text to the next.
// For a field or map entry, check the container, not the key.
func (w walker) persists(e ast.Expr) bool {
	if !w.loop.IsValid() {
		return false
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		obj := w.info.Uses[x]
		// A package variable can be declared after the function.
		return obj != nil && (obj.Pos() < w.loop || obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope())
	case *ast.SelectorExpr:
		return w.persists(x.X)
	case *ast.IndexExpr:
		return w.persists(x.X)
	case *ast.StarExpr:
		return w.persists(x.X)
	}
	return false
}

// Follow only + operands. Reading x in a call or slice is not appending to x.
func addsTo(e, target ast.Expr) bool {
	sum, ok := ast.Unparen(e).(*ast.BinaryExpr)
	if !ok || sum.Op != token.ADD {
		return false
	}
	return samePlace(sum.X, target) || samePlace(sum.Y, target) ||
		addsTo(sum.X, target) || addsTo(sum.Y, target)
}

// Compare the entire path, including receivers and keys. Two calls with the
// same spelling need not return the same key.
func samePlace(a, b ast.Expr) bool {
	b = ast.Unparen(b)
	switch x := ast.Unparen(a).(type) {
	case *ast.Ident:
		y, ok := b.(*ast.Ident)
		return ok && x.Name == y.Name
	case *ast.BinaryExpr:
		y, ok := b.(*ast.BinaryExpr)
		return ok && x.Op == y.Op && samePlace(x.X, y.X) && samePlace(x.Y, y.Y)
	case *ast.BasicLit:
		y, ok := b.(*ast.BasicLit)
		return ok && x.Value == y.Value
	case *ast.SelectorExpr:
		y, ok := b.(*ast.SelectorExpr)
		return ok && x.Sel.Name == y.Sel.Name && samePlace(x.X, y.X)
	case *ast.IndexExpr:
		y, ok := b.(*ast.IndexExpr)
		return ok && samePlace(x.X, y.X) && samePlace(x.Index, y.Index)
	case *ast.StarExpr:
		y, ok := b.(*ast.StarExpr)
		return ok && samePlace(x.X, y.X)
	}
	return false
}

// record adds a site unless the operands are numbers or the result, when it is
// an expression, is a constant.
func (w walker) record(n ast.Node, result ast.Expr, x, y ast.Expr, grows bool) {
	if result != nil && w.info.Types[result].Value != nil {
		return
	}
	certain := false
	for _, operand := range []ast.Expr{x, y} {
		switch w.kind(operand) {
		case isString:
			certain = true
		case isOther:
			return
		}
	}
	*w.sites = append(*w.sites, site{
		first:   int64(w.fset.Position(n.Pos()).Line),
		last:    int64(w.fset.Position(n.End()).Line),
		grows:   grows,
		literal: w.literal,
		certain: certain,
	})
}

type kind int

const (
	isUnknown kind = iota
	isString
	isOther
)

func (w walker) kind(e ast.Expr) kind {
	tv, ok := w.info.Types[e]
	if tv.Value != nil && tv.Value.Kind() == constant.String {
		return isString
	}
	if !ok || tv.Type == nil {
		if lit, ok := ast.Unparen(e).(*ast.BasicLit); ok && lit.Kind == token.STRING {
			return isString
		}
		return isUnknown
	}
	basic, ok := tv.Type.Underlying().(*types.Basic)
	switch {
	case !ok:
		// A type parameter may still be a string.
		if _, generic := tv.Type.(*types.TypeParam); generic {
			return isUnknown
		}
		return isOther
	case basic.Kind() == types.Invalid:
		return isUnknown
	case basic.Info()&types.IsString != 0:
		return isString
	}
	return isOther
}
