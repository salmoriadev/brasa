package bench

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
)

// position is a line and column in a file.
type position struct{ line, col int }

func (p position) before(q position) bool {
	return p.line < q.line || p.line == q.line && p.col < q.col
}

// extent is where a function is declared. Closures are inside it.
type extent struct {
	file       string // base name
	start, end position
}

// block is one entry of a coverage profile.
type block struct {
	file       string // import path and base name
	start, end position
}

// source is what the comparator needs from the source of a package.
type source struct {
	name     string // package name
	hasTests bool
	// functions maps a symbol such as "Func" or "T.Method" to its
	// declarations. Files for other platforms may declare it again.
	functions map[string][]extent
}

// readSource parses the package of the original version. Reads never leave the
// workspace, even through a symbolic link.
func readSource(ws verify.Workspace, pkg string) (src source, err error) {
	root, err := os.OpenRoot(ws.Dir)
	if err != nil {
		return source{}, fmt.Errorf("opening the workspace: %w", err)
	}
	defer func() { err = errors.Join(err, root.Close()) }()

	dir := path.Clean(pkg)
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return source{}, fmt.Errorf("reading package %s: %w", pkg, err)
	}
	src.functions = map[string][]extent{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		if strings.HasSuffix(name, "_test.go") {
			src.hasTests = true
			continue
		}
		text, err := fs.ReadFile(root.FS(), path.Join(dir, name))
		if err != nil {
			return source{}, fmt.Errorf("reading package %s: %w", pkg, err)
		}
		if err := src.add(name, text); err != nil {
			// The compiler is the judge of the code: a file it ignores
			// does not need to parse.
			continue
		}
	}
	return src, nil
}

func (s *source) add(name string, text []byte) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, text, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	if file.Name.Name != "main" || s.name == "" {
		s.name = file.Name.Name
	}
	at := func(p token.Pos) position {
		// Coverage ignores //line directives, so this does too.
		q := fset.PositionFor(p, false)
		return position{q.Line, q.Column}
	}
	for _, d := range file.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		symbol := fn.Name.Name
		if fn.Recv != nil && len(fn.Recv.List) == 1 {
			symbol = receiver(fn.Recv.List[0].Type) + "." + symbol
		}
		s.functions[symbol] = append(s.functions[symbol], extent{name, at(fn.Body.Pos()), at(fn.Body.End())})
	}
	return nil
}

// receiver returns the type name of a method receiver, without pointer and
// type parameters.
func receiver(e ast.Expr) string {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			e = t.X
		case *ast.ParenExpr:
			e = t.X
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

var pointerReceiver = regexp.MustCompile(`^\(\*([^()]+)\)\.`)

// find returns where the function of a finding is declared, or nil when it is
// not in this package. importPath is the import path of the package. Profiles
// name every main package "main" and escape dots in the last path element.
func (s source) find(function, importPath string) []extent {
	dir, last := path.Split(importPath)
	prefixes := []string{importPath, dir + strings.ReplaceAll(last, ".", "%2e")}
	if s.name == "main" {
		prefixes = append(prefixes, "main")
	}
	// A closure has no entry of its own: the function around it has its code.
	for _, name := range []string{function, finding.Enclosing(function)} {
		for _, prefix := range prefixes {
			symbol, ok := strings.CutPrefix(name, prefix+".")
			if !ok {
				continue
			}
			// T cannot have both T.M and (*T).M, so the pointer adds nothing.
			if found := s.functions[pointerReceiver.ReplaceAllString(symbol, "$1.")]; found != nil {
				return found
			}
		}
	}
	return nil
}

var profileLine = regexp.MustCompile(`^(.+):(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)$`)

// parseProfile reads a coverage profile printed after the output of a test
// binary and returns how many times each block ran.
func parseProfile(stdout []byte) (map[block]uint64, error) {
	start := bytes.LastIndex(stdout, []byte("\nmode: "))
	if start < 0 {
		return nil, errors.New("the output has no coverage profile")
	}
	_, body, _ := strings.Cut(string(stdout[start+1:]), "\n")
	counts := map[block]uint64{}
	for line := range strings.Lines(body) {
		m := profileLine.FindStringSubmatch(strings.TrimSuffix(line, "\n"))
		if m == nil {
			return nil, fmt.Errorf("malformed coverage line %q", line)
		}
		var n [6]uint64
		for i := range n {
			v, err := strconv.ParseUint(m[i+2], 10, 63)
			if err != nil {
				return nil, fmt.Errorf("malformed coverage line %q: %w", line, err)
			}
			n[i] = v
		}
		b := block{
			file:  m[1],
			start: position{int(n[0]), int(n[1])}, //nolint:gosec // parsed with 63 bits
			end:   position{int(n[2]), int(n[3])}, //nolint:gosec // parsed with 63 bits
		}
		counts[b] += n[5]
	}
	if len(counts) == 0 {
		return nil, errors.New("the coverage profile is empty")
	}
	return counts, nil
}

// executed says whether a run executed any of the extents more often than the
// idle run did. The idle run has no benchmark, so it removes what package
// initialization and TestMain execute.
func executed(extents []extent, run, idle map[block]uint64) bool {
	for b, count := range run {
		if count <= idle[b] {
			continue
		}
		for _, e := range extents {
			if path.Base(b.file) == e.file && !b.start.before(e.start) && !e.end.before(b.end) {
				return true
			}
		}
	}
	return false
}
