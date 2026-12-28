package propose

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/salmoriadev/brasa/internal/finding"
)

// fixRegex moves the compilation of constant patterns to package variables.
//
// The variable is shared by every call, so each result may only be used to call
// methods that do not change it.
func fixRegex(t *target, f finding.Finding) (string, []string, error) {
	// The stack says which call is hot, when it is known. The others, such as
	// regexp.MatchString, need another fix.
	if n := len(f.Stack); n >= 2 && !mustCompile(strings.TrimPrefix(f.Stack[n-2], "regexp.")) {
		return "", nil, unsupported("the pattern is compiled by %s", f.Stack[n-2])
	}
	pkg, info := t.check()
	if pkg == nil {
		return "", nil, unsupported("the package cannot be resolved")
	}

	base := lowerFirst(t.fn.Name.Name) + "Pattern"
	var edits []edit
	var taken []string
	var declarations strings.Builder
	var parents []ast.Node
	var failure error
	fail := func(format string, args ...any) { failure = unsupported(format, args...) }
	ast.Inspect(t.fn.Body, func(n ast.Node) bool {
		if n == nil {
			parents = parents[:len(parents)-1]
			return true
		}
		parents = append(parents, n)
		call, ok := n.(*ast.CallExpr)
		if !ok || failure != nil {
			return true
		}
		name, ok := regexpFunction(info, call.Fun)
		if !ok || !compiles(name) {
			return true
		}
		if !mustCompile(name) || len(call.Args) != 1 {
			fail("the function also calls regexp.%s", name)
			return true
		}
		if err := checkPattern(pkg, info, name, call.Args[0]); err != nil {
			failure = err
			return true
		}
		if !t.readOnly(info, parents) {
			fail("the compiled pattern is not only used to call methods that read it")
			return true
		}
		variable := t.freeName(base, taken)
		taken = append(taken, variable)
		start, end := t.offset(call.Pos()), t.offset(call.End())
		edits = append(edits, edit{start, end, variable})
		fmt.Fprintf(&declarations, "// %s is compiled once. It is safe for concurrent use.\nvar %s = %s\n\n",
			variable, variable, t.src[start:end])
		return true
	})
	if failure != nil {
		return "", nil, failure
	}
	if len(edits) == 0 {
		return "", nil, unsupported("the function does not call regexp.MustCompile")
	}
	edits = append(edits, edit{t.start(), t.start(), declarations.String()})
	return applyEdits(t.src, 0, len(t.src), edits), nil, nil
}

// regexpFunction returns the name of a function of package regexp.
func regexpFunction(info *types.Info, fun ast.Expr) (string, bool) {
	s, ok := ast.Unparen(fun).(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	id, ok := s.X.(*ast.Ident)
	if !ok {
		return "", false
	}
	name, ok := info.Uses[id].(*types.PkgName)
	return s.Sel.Name, ok && name.Imported().Path() == "regexp"
}

func mustCompile(name string) bool { return name == "MustCompile" || name == "MustCompilePOSIX" }

func compiles(name string) bool {
	switch name {
	case "Compile", "CompilePOSIX", "Match", "MatchString", "MatchReader":
		return true
	}
	return mustCompile(name)
}

// checkPattern accepts a valid constant that has the same value outside the
// function. An invalid pattern would now fail when the program starts.
func checkPattern(pkg *types.Package, info *types.Info, function string, arg ast.Expr) error {
	value := info.Types[arg].Value
	if value == nil || value.Kind() != constant.String {
		return unsupported("the pattern is not a constant")
	}
	local := false
	ast.Inspect(arg, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			object := info.Uses[id]
			local = local || object == nil || object.Parent() != pkg.Scope() && object.Parent() != types.Universe
		}
		return true
	})
	if local {
		return unsupported("the pattern depends on names of the function")
	}
	compile := regexp.Compile
	if function == "MustCompilePOSIX" {
		compile = regexp.CompilePOSIX
	}
	if _, err := compile(constant.StringVal(value)); err != nil {
		return unsupported("the pattern is not valid")
	}
	return nil
}

// readOnly reports whether the result of a call is only used to call methods
// that do not change it. The call is the last of parents.
func (t *target) readOnly(info *types.Info, parents []ast.Node) bool {
	if len(parents) < 2 {
		return false
	}
	call := parents[len(parents)-1]
	var name *ast.Ident
	switch p := parents[len(parents)-2].(type) {
	case *ast.SelectorExpr:
		return readMethod(p.Sel.Name) && len(parents) > 2 && isCallOf(parents[len(parents)-3], p)
	case *ast.AssignStmt:
		if p.Tok != token.DEFINE || len(p.Lhs) != 1 || p.Rhs[0] != call {
			return false
		}
		name, _ = p.Lhs[0].(*ast.Ident)
	case *ast.ValueSpec:
		if len(p.Names) != 1 || p.Type != nil {
			return false
		}
		name = p.Names[0]
	}
	object := info.Defs[name]
	if name == nil || object == nil {
		return false
	}
	uses, reads := 0, 0
	ast.Inspect(t.fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if info.Uses[n] == object {
				uses++
			}
		case *ast.CallExpr:
			if s, ok := n.Fun.(*ast.SelectorExpr); ok && readMethod(s.Sel.Name) {
				if id, ok := s.X.(*ast.Ident); ok && info.Uses[id] == object {
					reads++
				}
			}
		}
		return true
	})
	return uses == reads
}

func isCallOf(n ast.Node, fun ast.Expr) bool {
	call, ok := n.(*ast.CallExpr)
	return ok && call.Fun == fun
}

// readMethod recognizes the methods of Regexp that do not change it. The two
// that do are Longest and UnmarshalText.
func readMethod(name string) bool {
	switch name {
	case "Expand", "ExpandString", "LiteralPrefix", "NumSubexp", "Split", "String", "SubexpIndex", "SubexpNames":
		return true
	}
	return strings.HasPrefix(name, "Find") || strings.HasPrefix(name, "Match") || strings.HasPrefix(name, "ReplaceAll")
}

func lowerFirst(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[size:]
}
