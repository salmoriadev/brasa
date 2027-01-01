package propose

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"strings"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

// maxFileBytes is the largest source file a proposer edits.
const maxFileBytes = 1 << 20

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, args...))
}

// target is the function of a finding, in its source.
type target struct {
	path string
	src  []byte
	fset *token.FileSet
	file *ast.File
	fn   *ast.FuncDecl
	// siblings are the other files of the directory, tests included.
	siblings []*ast.File
}

// locate finds the function to fix. For a closure, that is the declared function
// around it. It returns ErrUnsupported when the source
// does not have exactly one function with that name in that file.
func locate(req Request) (*target, error) {
	f := req.Finding
	if req.Source == nil {
		return nil, unsupported("there is no source")
	}
	receiver, name, ok := splitSymbol(finding.Enclosing(f.Function))
	if !ok {
		return nil, unsupported("%q is not a function that can be edited", f.Function)
	}
	file, src, err := readFile(req.Source, f)
	if err != nil {
		return nil, unsupported("the file of the finding is not in the source: %v", err)
	}
	switch {
	case len(src) > maxFileBytes:
		return nil, unsupported("%s has %d bytes, the limit is %d", file, len(src), maxFileBytes)
	case strings.Contains(string(src), "\r"):
		return nil, unsupported("%s has carriage returns", file)
	case strings.ContainsFunc(file, func(r rune) bool { return r < ' ' || r == 0x7f }):
		return nil, unsupported("the name of the file has control characters")
	}

	t := &target{path: file, src: src, fset: token.NewFileSet()}
	if t.file, err = parser.ParseFile(t.fset, file, src, parser.ParseComments|parser.SkipObjectResolution); err != nil {
		return nil, unsupported("%s does not parse", file)
	}
	for _, decl := range t.file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != name || receiverOf(fn) != receiver {
			continue
		}
		if t.fn != nil || fn.Body == nil {
			return nil, unsupported("%s is not a single function with a body", f.Function)
		}
		t.fn = fn
	}
	if t.fn == nil {
		return nil, unsupported("%s is not in %s", f.Function, file)
	}

	entries, err := fs.ReadDir(req.Source, path.Dir(file))
	if err != nil {
		return nil, unsupported("the package cannot be read: %v", err)
	}
	for _, e := range entries {
		other := path.Join(path.Dir(file), e.Name())
		if !e.Type().IsRegular() || path.Ext(other) != ".go" || other == file {
			continue
		}
		data, err := fs.ReadFile(req.Source, other)
		if err != nil {
			return nil, unsupported("the package cannot be read: %v", err)
		}
		// A file that does not parse could hide a name that a new one repeats.
		parsed, err := parser.ParseFile(t.fset, other, data, parser.SkipObjectResolution)
		if err != nil {
			return nil, unsupported("%s does not parse", other)
		}
		t.siblings = append(t.siblings, parsed)
	}
	return t, nil
}

// readFile reads the file of a finding. A binary built with -trimpath records
// the import path instead of the path inside the module.
func readFile(source fs.FS, f finding.Finding) (string, []byte, error) {
	src, err := diff.ReadOriginal(source, f.File)
	if err == nil {
		return f.File, src, nil
	}
	if name, ok := strings.CutPrefix(f.File, f.Module+"/"); ok && f.Module != "" {
		src, err = diff.ReadOriginal(source, name)
		return name, src, err
	}
	return "", nil, err
}

// splitSymbol reads a name as a profile has it, such as "example.com/a/b.F" or
// "example.com/a/b.(*T).M". The receiver keeps its star.
func splitSymbol(function string) (receiver, name string, ok bool) {
	_, symbol, ok := strings.Cut(function[strings.LastIndexByte(function, '/')+1:], ".")
	if !ok {
		return "", "", false
	}
	if at := strings.LastIndexByte(symbol, '.'); at >= 0 {
		receiver, name = symbol[:at], symbol[at+1:]
		if inner, found := strings.CutPrefix(receiver, "("); found {
			receiver = strings.TrimSuffix(inner, ")")
		}
	} else {
		name = symbol
	}
	valid := token.IsIdentifier(name) && (receiver == "" || token.IsIdentifier(strings.TrimPrefix(receiver, "*")))
	// A package may have many functions called init.
	return receiver, name, valid && (receiver != "" || name != "init")
}

// receiverOf returns the type of the receiver, without type parameters.
func receiverOf(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return ""
	}
	star := ""
	expr := fn.Recv.List[0].Type
	for {
		switch e := expr.(type) {
		case *ast.ParenExpr:
			expr = e.X
		case *ast.StarExpr:
			star, expr = "*", e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		case *ast.Ident:
			return star + e.Name
		default:
			return "?"
		}
	}
}

// offset returns the position of a node in the file. It ignores //line comments.
func (t *target) offset(pos token.Pos) int { return t.fset.File(pos).Offset(pos) }

func (t *target) line(pos token.Pos) int64 {
	return int64(t.fset.PositionFor(pos, false).Line)
}

// start is where the function begins, with its documentation.
func (t *target) start() int {
	if t.fn.Doc != nil {
		return t.offset(t.fn.Doc.Pos())
	}
	return t.offset(t.fn.Pos())
}

// check resolves the names and types of the package. Imports are not loaded, so
// everything that comes from them has no type.
func (t *target) check() (*types.Package, *types.Info) {
	files := []*ast.File{t.file}
	for _, f := range t.siblings {
		test := strings.HasSuffix(t.fset.File(f.Pos()).Name(), "_test.go")
		if !test && f.Name.Name == t.file.Name.Name {
			files = append(files, f)
		}
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	conf := types.Config{Importer: noImporter{}, Error: func(error) {}, FakeImportC: true}
	pkg, _ := conf.Check(path.Dir(t.path), t.fset, files, info)
	return pkg, info
}

type noImporter struct{}

func (noImporter) Import(string) (*types.Package, error) {
	return nil, errors.New("imports are not loaded")
}

// freeName returns a name that appears nowhere in the package nor in taken.
func (t *target) freeName(base string, taken []string) string {
	used := map[string]bool{}
	for _, name := range taken {
		used[name] = true
	}
	for _, f := range append([]*ast.File{t.file}, t.siblings...) {
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				used[id.Name] = true
			}
			return true
		})
	}
	name := base
	for i := 2; used[name] || types.Universe.Lookup(name) != nil || token.IsKeyword(name); i++ {
		name = fmt.Sprintf("%s%d", base, i)
	}
	return name
}
