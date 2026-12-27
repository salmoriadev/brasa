// Package scope judges a patch by its text, before anything runs. A patch may
// only edit existing production Go files of the package of its finding, within a
// limit of lines, and may not bring directives, cgo or risky imports. Any doubt
// is a refusal.
package scope

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

// DefaultMaxChangedLines is the limit of added plus removed lines.
const DefaultMaxChangedLines = 60

// maxBytesPerLine bounds the added text, so that the line limit cannot be
// bypassed with a few huge lines.
const maxBytesPerLine = 200

// allowedImports is what the fixes of regex-hot and concat-loop can need.
var allowedImports = []string{
	"bytes", "errors", "fmt", "maps", "regexp", "slices", "sort", "strconv",
	"strings", "sync", "unicode", "unicode/utf8",
}

// Checker implements verify.ScopeChecker.
type Checker struct {
	// MaxChangedLines is the limit of added plus removed lines of the whole
	// patch. Zero means DefaultMaxChangedLines.
	MaxChangedLines int
}

var _ verify.ScopeChecker = Checker{}

type refusal struct {
	reason verify.Reason
	detail string
}

func (r *refusal) Error() string { return r.detail }

func refuse(reason verify.Reason, format string, args ...any) error {
	return &refusal{reason, fmt.Sprintf(format, args...)}
}

// Check implements verify.ScopeChecker. When a patch breaks several rules, the
// reason is the first one in the order of the constants of package verify.
func (c Checker) Check(patch verify.Patch, base fs.FS) verify.ScopeDecision {
	changed, err := c.check(patch, base)
	if err == nil {
		return verify.ScopeDecision{Allowed: true, Reason: verify.ReasonAccepted, Changed: changed}
	}
	decision := verify.ScopeDecision{Reason: verify.ReasonPatchInvalid, Detail: err.Error(), Changed: changed}
	var r *refusal
	if errors.As(err, &r) {
		decision.Reason = r.reason
	}
	return decision
}

type version struct{ before, after []byte }

func (c Checker) check(patch verify.Patch, base fs.FS) (map[string][]int, error) {
	files, err := diff.Parse(patch.Diff)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if err := checkFile(f); err != nil {
			return nil, err
		}
	}

	dir, err := packageDir(patch.Finding, base)
	if err != nil {
		return nil, refuse(verify.ReasonUnrelatedFile, "%v", err)
	}
	for _, f := range files {
		if path.Dir(f.Path) != dir {
			return nil, refuse(verify.ReasonUnrelatedFile, "%s is outside the package of the finding, %s", f.Path, dir)
		}
	}

	changed := map[string][]int{}
	versions := map[string]version{}
	for _, f := range files {
		before, err := diff.ReadOriginal(base, f.Path)
		if err != nil {
			return nil, err
		}
		if err := checkProduction(f.Path, before); err != nil {
			return nil, err
		}
		after, added, err := f.Apply(before)
		if err != nil {
			return nil, err
		}
		versions[f.Path] = version{before, after}
		changed[f.Path] = append([]int{}, added...)
	}
	for _, f := range files {
		if err := checkDirectives(f.Path, versions[f.Path]); err != nil {
			return changed, err
		}
	}
	for _, f := range files {
		if err := checkImports(f.Path, versions[f.Path]); err != nil {
			return changed, err
		}
	}
	return changed, c.checkSize(files)
}

func checkFile(f diff.File) error {
	forbidden := func(why string) error {
		return refuse(verify.ReasonForbiddenFile, "%.200s: %s", f.Path, why)
	}
	if f.Kind != diff.Modify {
		return forbidden(string(f.Kind) + " is not allowed, only edits of existing files")
	}
	if !fs.ValidPath(f.Path) || strings.Contains(f.Path, `\`) {
		return forbidden("the path is not a clean path inside the module")
	}
	parts := strings.Split(f.Path, "/")
	name := parts[len(parts)-1]
	// Lower case, so that a case-insensitive disk does not hide a test file.
	lower := strings.ToLower(name)
	switch {
	case path.Ext(name) != ".go":
		return forbidden("not a Go file")
	case strings.HasSuffix(lower, "_test.go"):
		return forbidden("tests and benchmarks cannot change")
	}
	for _, part := range parts {
		p := strings.ToLower(part)
		if p == "vendor" || p == "testdata" || strings.HasPrefix(p, ".") || strings.HasPrefix(p, "_") {
			return forbidden("not production code of the module")
		}
	}
	return nil
}

// packageDir finds the directory of the package of the finding, relative to the
// module root. It uses the function name and the file and refuses to guess when
// they disagree or when neither is enough.
func packageDir(f finding.Finding, base fs.FS) (string, error) {
	fromFunction, okFunction := dirOfFunction(f)
	fromFile, okFile := dirOfFile(f, base)
	switch {
	case okFunction && okFile && fromFunction != fromFile:
		return "", fmt.Errorf("the function and the file of the finding are in different packages, %s and %s", fromFunction, fromFile)
	case okFunction:
		return fromFunction, nil
	case okFile:
		return fromFile, nil
	}
	return "", errors.New("the package of the finding is unknown")
}

func dirOfFunction(f finding.Finding) (string, bool) {
	name, _, _ := strings.Cut(f.Function, "[") // type arguments may have slashes
	slash := strings.LastIndex(name, "/") + 1
	last, _, ok := strings.Cut(name[slash:], ".")
	if !ok || f.Module == "" {
		return "", false
	}
	// The linker escapes dots in the last element of the import path.
	return insideModule(name[:slash]+strings.ReplaceAll(last, "%2e", "."), f.Module)
}

// insideModule turns an import path into a directory relative to the module.
func insideModule(importPath, module string) (string, bool) {
	if importPath == module {
		return ".", true
	}
	dir, ok := strings.CutPrefix(importPath, module+"/")
	return dir, ok && fs.ValidPath(dir)
}

func dirOfFile(f finding.Finding, base fs.FS) (string, bool) {
	name := f.File
	// Binaries built with -trimpath record the import path instead.
	if rest, ok := strings.CutPrefix(name, f.Module); ok && f.Module != "" {
		if strings.HasPrefix(rest, "@") {
			_, rest, _ = strings.Cut(rest, "/")
		}
		name = strings.TrimPrefix(rest, "/")
	}
	if _, err := diff.ReadOriginal(base, name); err != nil {
		return "", false
	}
	return path.Dir(name), true
}

// directive matches what the go tools treat as a directive comment, including
// the ones that silence linters.
var directive = regexp.MustCompile(`^//([a-z0-9]+:[a-z0-9]|line |extern |export |[ \t]*\+build)|^/\*line `)

// directives lists each directive with its own source line and the line of the
// next code after it, because moving code around a directive changes what it
// applies to.
func directives(src []byte) []string {
	lines := strings.Split(string(src), "\n")
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(src))
	// Errors are ignored: a file that does not scan does not compile either.
	s.Init(file, src, func(token.Position, string) {}, scanner.ScanComments)
	lineAt := func(pos token.Pos) string {
		// PositionFor ignores //line comments, which could hide the real place.
		return strings.TrimSpace(lines[file.PositionFor(pos, false).Line-1])
	}
	var found []string
	waiting := 0 // directives at the end of found that have no code after them yet
	for {
		pos, tok, lit := s.Scan()
		switch {
		case tok == token.EOF:
			return found
		case tok == token.COMMENT:
			if directive.MatchString(lit) {
				found = append(found, lineAt(pos)+"\n")
				waiting++
			}
		case tok == token.SEMICOLON && lit == "\n": // inserted by the scanner
		default:
			for ; waiting > 0; waiting-- {
				found[len(found)-waiting] += lineAt(pos)
			}
		}
	}
}

func checkDirectives(name string, v version) error {
	if !slices.Equal(directives(v.before), directives(v.after)) {
		return refuse(verify.ReasonForbiddenDirective, "%s: a compiler, build or linter directive was added, removed or moved", name)
	}
	return nil
}

type importSpec struct{ name, path string }

func imports(src []byte) ([]importSpec, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var specs []importSpec
	for _, i := range file.Imports {
		p, err := strconv.Unquote(i.Path.Value)
		if err != nil {
			return nil, err
		}
		specs = append(specs, importSpec{importName(i), p})
	}
	return specs, nil
}

func importName(i *ast.ImportSpec) string {
	if i.Name == nil {
		return ""
	}
	return i.Name.Name
}

// checkProduction refuses files that look like production code by name but are
// not plain Go production code.
func checkProduction(name string, before []byte) error {
	specs, err := imports(before)
	if err != nil {
		return fmt.Errorf("%w: the original %s does not parse: %w", verify.ErrPatchInvalid, name, err)
	}
	for _, i := range specs {
		// Comments above import "C" are C code, so any edit could be cgo.
		if i.path == "C" {
			return refuse(verify.ReasonForbiddenFile, "%s uses cgo", name)
		}
		if i.path == "testing" || strings.HasPrefix(i.path, "testing/") {
			return refuse(verify.ReasonForbiddenFile, "%s is test support code", name)
		}
	}
	return nil
}

func checkImports(name string, v version) error {
	before, err := imports(v.before)
	if err != nil {
		return err
	}
	after, err := imports(v.after)
	if err != nil {
		return fmt.Errorf("%w: the new %s does not parse: %w", verify.ErrPatchInvalid, name, err)
	}
	for _, i := range after {
		if slices.Contains(before, i) {
			continue
		}
		if !slices.Contains(allowedImports, i.path) || i.name == "." || i.name == "_" {
			return refuse(verify.ReasonForbiddenImport, "%s: new import %s %q is not in the allow list", name, i.name, i.path)
		}
	}
	return nil
}

func (c Checker) checkSize(files []diff.File) error {
	limit := c.MaxChangedLines
	if limit <= 0 {
		limit = DefaultMaxChangedLines
	}
	lines, size := 0, 0
	for _, f := range files {
		for _, h := range f.Hunks {
			for _, l := range h.Lines {
				if l.Op != ' ' {
					lines++
				}
				if l.Op == '+' {
					size += len(l.Text)
				}
			}
		}
	}
	if lines > limit {
		return refuse(verify.ReasonTooLarge, "%d changed lines, the limit is %d", lines, limit)
	}
	if size > limit*maxBytesPerLine {
		return refuse(verify.ReasonTooLarge, "%d added bytes, the limit is %d", size, limit*maxBytesPerLine)
	}
	return nil
}
