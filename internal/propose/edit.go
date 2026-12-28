package propose

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

// edit replaces the bytes from start to end.
type edit struct {
	start, end int
	text       string
}

// applyEdits returns the bytes of src between from and to, with the edits that
// are inside this range. Edits must not overlap.
func applyEdits(src []byte, from, to int, edits []edit) string {
	edits = slices.Clone(edits)
	slices.SortStableFunc(edits, func(a, b edit) int { return cmp.Compare(a.start, b.start) })
	var out strings.Builder
	for _, e := range edits {
		if e.start < from || e.end > to {
			continue
		}
		out.Write(src[from:e.start])
		out.WriteString(e.text)
		from = e.end
	}
	out.Write(src[from:to])
	return out.String()
}

// diffTo turns the new content of the file into a unified diff, after fixing its
// imports. The diff is read back with the parser of the gate, so that a mistake
// here never becomes a patch.
func (t *target) diffTo(content string, newImports []string) (string, error) {
	content, err := fixImports(t.file, content, newImports)
	if err != nil {
		return "", err
	}
	// Format only files that were formatted, or the diff would touch other code.
	if formatted, err := format.Source(t.src); err == nil && bytes.Equal(formatted, t.src) {
		after, err := format.Source([]byte(content))
		if err != nil {
			return "", errors.New("the new code does not parse")
		}
		content = string(after)
	}
	text, err := unified(t.path, string(t.src), content)
	if err != nil {
		return "", err
	}
	files, err := diff.Parse(text)
	if err != nil {
		return "", err
	}
	if len(files) != 1 || files[0].Path != t.path {
		return "", errors.New("the diff names another file")
	}
	after, _, err := files[0].Apply(t.src)
	if err != nil {
		return "", err
	}
	if string(after) != content {
		return "", errors.New("the diff does not produce the new code")
	}
	return text, nil
}

// fixImports adds the imports that are missing and removes the ones that the new
// code stopped using.
func fixImports(before *ast.File, content string, add []string) (string, error) {
	for _, name := range add {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "", content, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return "", errors.New("the new code does not parse")
		}
		if !slices.ContainsFunc(file.Imports, func(i *ast.ImportSpec) bool { return importPath(i) == name && i.Name == nil }) {
			e := importEdit(fset, file, content, name)
			content = applyEdits([]byte(content), 0, len(content), []edit{e})
		}
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", content, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return "", errors.New("the new code does not parse")
	}
	usedBefore, usedAfter := qualifiers(before), qualifiers(file)
	var edits []edit
	for _, i := range file.Imports {
		name := path.Base(importPath(i))
		if i.Name != nil {
			name = i.Name.Name
		}
		// A name that was not used before is not the real name of the package.
		if !usedBefore[name] || usedAfter[name] {
			continue
		}
		start, end := i.Pos(), i.End()
		for _, d := range file.Decls {
			if g, ok := d.(*ast.GenDecl); ok && !g.Lparen.IsValid() && len(g.Specs) == 1 && g.Specs[0] == i {
				start = g.Pos()
			}
		}
		e := edit{fset.Position(start).Offset, fset.Position(end).Offset, ""}
		// Remove the whole line when there is nothing else in it.
		lineStart := strings.LastIndexByte(content[:e.start], '\n') + 1
		if rest, _, ok := strings.Cut(content[e.end:], "\n"); ok && strings.TrimSpace(content[lineStart:e.start]+rest) == "" {
			e.start, e.end = lineStart, e.end+len(rest)+1
		}
		edits = append(edits, e)
	}
	return applyEdits([]byte(content), 0, len(content), edits), nil
}

func importPath(i *ast.ImportSpec) string {
	p, _ := strconv.Unquote(i.Path.Value)
	return p
}

// importEdit adds an import in order to the first group of the file.
func importEdit(fset *token.FileSet, file *ast.File, content, name string) edit {
	quoted := strconv.Quote(name)
	at := func(pos token.Pos, text string) edit {
		offset := fset.PositionFor(pos, false).Offset
		return edit{offset, offset, text}
	}
	for _, d := range file.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			break
		}
		if len(g.Specs) == 0 || importPath(g.Specs[0].(*ast.ImportSpec)) == "C" {
			continue
		}
		if !g.Lparen.IsValid() {
			spec := g.Specs[0].(*ast.ImportSpec)
			start, end := fset.PositionFor(spec.Pos(), false).Offset, fset.PositionFor(spec.End(), false).Offset
			both := []string{content[start:end], quoted}
			if importPath(spec) > name {
				slices.Reverse(both)
			}
			return edit{start, end, "(\n\t" + strings.Join(both, "\n\t") + "\n)"}
		}
		var last *ast.ImportSpec
		for _, s := range g.Specs {
			spec := s.(*ast.ImportSpec)
			start := spec.Pos()
			if spec.Doc != nil {
				start = spec.Doc.Pos()
			}
			if last != nil && fset.PositionFor(start, false).Line > fset.PositionFor(last.End(), false).Line+1 {
				break // the next group
			}
			if importPath(spec) > name {
				return at(start, quoted+"\n\t")
			}
			last = spec
		}
		end := last.End()
		if last.Comment != nil {
			end = last.Comment.End()
		}
		return at(end, "\n\t"+quoted)
	}
	return at(file.Name.End(), "\n\nimport "+quoted)
}

// qualifiers returns every name used as in name.Selector.
func qualifiers(file *ast.File) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := s.X.(*ast.Ident); ok {
				names[id.Name] = true
			}
		}
		return true
	})
	return names
}

const (
	contextLines = 3
	// maxDistance bounds the work of comparing two files. The gate accepts far
	// fewer changed lines than this.
	maxDistance = 1000
)

// unified writes the difference between two versions of a file.
func unified(name, before, after string) (string, error) {
	lines, err := compare(splitLines(before), splitLines(after))
	if err != nil {
		return "", err
	}
	changed := func(l diff.Line) bool { return l.Op != ' ' }
	if !slices.ContainsFunc(lines, changed) {
		return "", errors.New("the new code is equal to the original")
	}

	var out strings.Builder
	fmt.Fprintf(&out, "--- a/%s\n+++ b/%s\n", name, name)
	oldLine, newLine := 1, 1 // of lines[at]
	for at := 0; at < len(lines); {
		first := slices.IndexFunc(lines[at:], changed)
		if first < 0 {
			break
		}
		start := max(at, at+first-contextLines)
		oldLine, newLine = oldLine+start-at, newLine+start-at
		// The hunk ends where the unchanged lines are too many to join the next.
		last := at + first
		for i := last; i < len(lines) && i <= last+2*contextLines+1; i++ {
			if changed(lines[i]) {
				last = i
			}
		}
		end := min(len(lines), last+1+contextLines)

		oldCount, newCount := 0, 0
		var body strings.Builder
		for _, l := range lines[start:end] {
			if l.Op != '+' {
				oldCount++
			}
			if l.Op != '-' {
				newCount++
			}
			body.WriteByte(l.Op)
			body.WriteString(l.Text)
			if !strings.HasSuffix(l.Text, "\n") {
				body.WriteString("\n\\ No newline at end of file\n")
			}
		}
		// With no lines, the format wants the line before.
		oldStart, newStart := oldLine, newLine
		if oldCount == 0 {
			oldStart--
		}
		if newCount == 0 {
			newStart--
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n%s", oldStart, oldCount, newStart, newCount, body.String())
		oldLine, newLine, at = oldLine+oldCount, newLine+newCount, end
	}
	return out.String(), nil
}

func splitLines(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// compare finds the shortest list of changes from a to b with the algorithm of
// Myers. Removed lines come before added ones.
func compare(a, b []string) ([]diff.Line, error) {
	// ends[k+d] is how far in a the best path on diagonal k = x-y goes.
	var trace [][]int
	ends := []int{0}
	for d := 0; ; d++ {
		if d > maxDistance {
			return nil, fmt.Errorf("more than %d changed lines", maxDistance)
		}
		next := make([]int, 2*d+1)
		done := false
		for k := -d; k <= d; k += 2 {
			x := 0
			if d > 0 {
				x = step(ends, d, k)
			}
			for x < len(a) && x-k < len(b) && a[x] == b[x-k] {
				x++
			}
			next[k+d] = x
			done = done || x >= len(a) && x-k >= len(b)
		}
		trace = append(trace, next)
		if done {
			break
		}
		ends = next
	}

	var lines []diff.Line
	x, y := len(a), len(b)
	for d := len(trace) - 1; d >= 0; d-- {
		k := x - y
		from := 0 // x right after the change of this step
		if d > 0 {
			from = step(trace[d-1], d, k)
		}
		for ; x > from; x, y = x-1, y-1 {
			lines = append(lines, diff.Line{Op: ' ', Text: a[x-1]})
		}
		if d == 0 {
			break
		}
		if down(trace[d-1], d, k) {
			y--
			lines = append(lines, diff.Line{Op: '+', Text: b[y]})
		} else {
			x--
			lines = append(lines, diff.Line{Op: '-', Text: a[x]})
		}
	}
	slices.Reverse(lines)
	return lines, nil
}

// down reports whether the best path to diagonal k with d changes ends by adding
// a line, given the paths with d-1 changes.
func down(ends []int, d, k int) bool {
	// The previous diagonals go from -(d-1) to d-1, at index diagonal+d-1.
	return k == -d || k != d && ends[k-1+d-1] < ends[k+1+d-1]
}

func step(ends []int, d, k int) int {
	if down(ends, d, k) {
		return ends[k+1+d-1]
	}
	return ends[k-1+d-1] + 1
}
