// Package diff reads and applies unified diffs from an untrusted author.
//
// The scope check and the sandbox share this parser on purpose: what was judged
// is exactly what is applied. It is much stricter than git or patch. There is
// no fuzz, no offset and no tolerance for text it does not understand.
package diff

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/salmoriadev/brasa/internal/verify"
)

// MaxBytes is the largest accepted diff.
const MaxBytes = 1 << 20

// Kind says what a diff does to one file.
type Kind string

// Kinds. Only Modify can be applied; the others exist so that a refusal can say
// what was attempted.
const (
	Modify     Kind = "modify"
	Create     Kind = "create"
	Delete     Kind = "delete"
	Rename     Kind = "rename or copy"
	ModeChange Kind = "mode change"
	Special    Kind = "symlink or submodule"
	Binary     Kind = "binary change"
)

// File is the change of one file.
type File struct {
	// Path is slash-separated, without the a/ or b/ prefix. It is NOT validated:
	// it may be absolute or contain "..". For a kind other than Modify it may be
	// only a description taken from the header.
	Path  string
	Kind  Kind
	Hunks []Hunk
}

// Hunk is one block of changes. Line numbers start at 1.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	Lines              []Line
}

// Line is one line of a hunk.
type Line struct {
	// Op is ' ', '-' or '+'.
	Op byte
	// Text includes the line ending, which is absent only on the last line of a
	// file that does not end in a newline.
	Text string
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", verify.ErrPatchInvalid, fmt.Sprintf(format, args...))
}

type parser struct {
	lines []string // each with its line ending
	pos   int
}

func (p *parser) peek() (string, bool) {
	if p.pos >= len(p.lines) {
		return "", false
	}
	return p.lines[p.pos], true
}

// header returns the current line without "\n" when it starts with prefix.
func (p *parser) header(prefix string) (string, bool) {
	l, ok := p.peek()
	if !ok || !strings.HasPrefix(l, prefix) {
		return "", false
	}
	return strings.TrimSuffix(l[len(prefix):], "\n"), true
}

func (p *parser) errorf(format string, args ...any) error {
	return invalid("line %d: %s", p.pos+1, fmt.Sprintf(format, args...))
}

// Parse reads a unified diff, with or without git headers. Errors match
// verify.ErrPatchInvalid.
func Parse(text string) ([]File, error) {
	if len(text) > MaxBytes {
		return nil, invalid("diff has %d bytes, the limit is %d", len(text), MaxBytes)
	}
	if strings.TrimSpace(text) == "" {
		return nil, invalid("diff is empty")
	}
	p := &parser{lines: strings.SplitAfter(text, "\n")}
	if last := len(p.lines) - 1; p.lines[last] == "" {
		p.lines = p.lines[:last]
	}
	var files []File
	seen := map[string]bool{}
	for p.pos < len(p.lines) {
		if p.onlyBlankLeft() {
			break
		}
		f, err := p.file()
		if err != nil {
			return nil, err
		}
		if seen[f.Path] {
			return nil, invalid("file %q appears more than once", f.Path)
		}
		seen[f.Path] = true
		files = append(files, f)
	}
	return files, nil
}

func (p *parser) onlyBlankLeft() bool {
	for _, l := range p.lines[p.pos:] {
		if l != "\n" {
			return false
		}
	}
	return true
}

func (p *parser) file() (File, error) {
	f := File{Kind: Modify}
	gitNames, isGit := p.header("diff --git ")
	if isGit {
		p.pos++
		if err := p.extendedHeaders(&f); err != nil {
			return File{}, err
		}
	}
	oldName, ok := p.header("--- ")
	if !ok {
		if isGit && f.Kind != Modify {
			f.Path = gitNames
			return f, nil
		}
		return File{}, p.errorf("expected a file header")
	}
	p.pos++
	newName, ok := p.header("+++ ")
	if !ok {
		return File{}, p.errorf("expected the +++ header")
	}
	p.pos++

	oldRaw, _, _ := strings.Cut(oldName, "\t")
	newRaw, _, _ := strings.Cut(newName, "\t")
	oldPath, oldNull, err := parsePath(oldRaw, "a/")
	if err != nil {
		return File{}, err
	}
	newPath, newNull, err := parsePath(newRaw, "b/")
	if err != nil {
		return File{}, err
	}
	f.Path = newPath
	switch {
	case oldNull && newNull:
		return File{}, p.errorf("both sides are /dev/null")
	case oldNull:
		f.Kind = Create
	case newNull:
		f.Kind, f.Path = Delete, oldPath
	case oldPath != newPath:
		f.Kind = Rename
	}
	if isGit && f.Kind == Modify && gitNames != oldRaw+" "+newRaw {
		return File{}, p.errorf("the diff --git header names other files")
	}
	return f, p.hunks(&f)
}

// extendedHeaders reads the git lines between "diff --git" and "---".
func (p *parser) extendedHeaders(f *File) error {
	for ; ; p.pos++ {
		l, ok := p.peek()
		if !ok || strings.HasPrefix(l, "--- ") || strings.HasPrefix(l, "diff --git ") {
			return nil
		}
		l = strings.TrimSuffix(l, "\n")
		key := func(prefixes ...string) bool {
			for _, prefix := range prefixes {
				if strings.HasPrefix(l, prefix) {
					return true
				}
			}
			return false
		}
		switch {
		case key("index "):
			fields := strings.Fields(l)
			if len(fields) == 3 && fields[2] != "100644" && fields[2] != "100755" {
				f.Kind = Special
			}
		case key("new file mode "):
			f.Kind = Create
		case key("deleted file mode "):
			f.Kind = Delete
		case key("old mode ", "new mode "):
			f.Kind = ModeChange
		case key("similarity index ", "dissimilarity index ", "rename from ", "rename to ", "copy from ", "copy to "):
			f.Kind = Rename
		case key("Binary files "):
			f.Kind = Binary
		case key("GIT binary patch"):
			// The payload is irrelevant, since binary changes never apply.
			f.Kind = Binary
			for {
				l, ok := p.peek()
				if !ok || strings.HasPrefix(l, "diff --git ") {
					return nil
				}
				p.pos++
			}
		default:
			return p.errorf("unknown header %q", clip(l))
		}
	}
}

// parsePath decodes a name of a --- or +++ header.
func parsePath(raw, prefix string) (name string, null bool, err error) {
	if raw == "/dev/null" {
		return "", true, nil
	}
	name = raw
	if strings.HasPrefix(raw, `"`) {
		if name, err = unquote(raw); err != nil {
			return "", false, err
		}
	}
	name, ok := strings.CutPrefix(name, prefix)
	if !ok || name == "" {
		return "", false, invalid("path %q does not start with %s", clip(raw), prefix)
	}
	for i := range len(name) {
		if name[i] < ' ' || name[i] == 0x7f {
			return "", false, invalid("path %q has a control character", clip(name))
		}
	}
	return name, false, nil
}

// unquote decodes the C-style quoting of git, where \ooo is one byte.
func unquote(raw string) (string, error) {
	bad := invalid("badly quoted path %q", clip(raw))
	if len(raw) < 2 || raw[len(raw)-1] != '"' {
		return "", bad
	}
	body := raw[1 : len(raw)-1]
	var out strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '"' {
			return "", bad
		}
		if c != '\\' {
			out.WriteByte(c)
			continue
		}
		if i++; i >= len(body) {
			return "", bad
		}
		if at := strings.IndexByte(`abtnvfr"\`, body[i]); at >= 0 {
			out.WriteByte("\a\b\t\n\v\f\r\"\\"[at])
			continue
		}
		if i+3 > len(body) {
			return "", bad
		}
		n, err := strconv.ParseUint(body[i:i+3], 8, 8)
		if err != nil {
			return "", bad
		}
		out.WriteByte(byte(n))
		i += 2
	}
	return out.String(), nil
}

func (p *parser) hunks(f *File) error {
	oldEnd, delta := 0, 0
	for {
		if _, ok := p.header("@@ "); !ok {
			break
		}
		h, err := p.hunk()
		if err != nil {
			return err
		}
		if h.oldFirst() <= oldEnd {
			return p.errorf("hunks overlap or are out of order")
		}
		if h.newFirst() != h.oldFirst()+delta {
			return p.errorf("hunk start does not match the previous hunks")
		}
		oldEnd = h.oldFirst() + h.OldLines - 1
		delta += h.NewLines - h.OldLines
		f.Hunks = append(f.Hunks, h)
	}
	if len(f.Hunks) == 0 && f.Kind == Modify {
		return p.errorf("file %q has no hunks", clip(f.Path))
	}
	return nil
}

// oldFirst is the number of the first old line of the hunk. With no old lines,
// the format gives the line before the insertion instead.
func (h Hunk) oldFirst() int {
	if h.OldLines == 0 {
		return h.OldStart + 1
	}
	return h.OldStart
}

func (h Hunk) newFirst() int {
	if h.NewLines == 0 {
		return h.NewStart + 1
	}
	return h.NewStart
}

func (p *parser) hunk() (Hunk, error) {
	var h Hunk
	head, _ := p.header("@@ ")
	ranges, _, ok := strings.Cut(head, " @@")
	oldRange, newRange, ok2 := strings.Cut(ranges, " ")
	if !ok || !ok2 {
		return h, p.errorf("bad hunk header")
	}
	var err1, err2 error
	h.OldStart, h.OldLines, err1 = parseRange(oldRange, "-")
	h.NewStart, h.NewLines, err2 = parseRange(newRange, "+")
	if err := errors.Join(err1, err2); err != nil {
		return h, p.errorf("bad hunk header")
	}
	p.pos++

	oldLeft, newLeft, changes := h.OldLines, h.NewLines, 0
	for oldLeft > 0 || newLeft > 0 {
		l, ok := p.peek()
		if !ok {
			return h, p.errorf("hunk is shorter than its header says")
		}
		op := l[0]
		switch op {
		case ' ':
			oldLeft--
			newLeft--
		case '-':
			oldLeft--
			changes++
		case '+':
			newLeft--
			changes++
		default:
			return h, p.errorf("unexpected line inside a hunk")
		}
		if oldLeft < 0 || newLeft < 0 {
			return h, p.errorf("hunk does not match the size in its header")
		}
		if !strings.HasSuffix(l, "\n") {
			return h, p.errorf("the diff is cut in the middle of a line")
		}
		p.pos++
		text := l[1:]
		if next, ok := p.peek(); ok && strings.HasPrefix(next, `\`) {
			if strings.TrimSuffix(next, "\n") != `\ No newline at end of file` {
				return h, p.errorf("unexpected line inside a hunk")
			}
			text = strings.TrimSuffix(text, "\n")
			if text == "" {
				return h, p.errorf("an empty line without a newline is not a line")
			}
			p.pos++
		}
		h.Lines = append(h.Lines, Line{Op: op, Text: text})
	}
	if changes == 0 {
		return h, p.errorf("hunk changes nothing")
	}
	return h, nil
}

func parseRange(s, sign string) (start, count int, err error) {
	s, ok := strings.CutPrefix(s, sign)
	if !ok {
		return 0, 0, errors.New("missing sign")
	}
	first, second, hasCount := strings.Cut(s, ",")
	// 31 bits keep every later sum far from overflowing.
	a, err := strconv.ParseUint(first, 10, 31)
	if err != nil {
		return 0, 0, err
	}
	b := uint64(1)
	if hasCount {
		if b, err = strconv.ParseUint(second, 10, 31); err != nil {
			return 0, 0, err
		}
	}
	if a == 0 && b != 0 {
		return 0, 0, errors.New("line 0 does not exist")
	}
	return int(a), int(b), nil
}

// Apply returns the new content of the file and the numbers of the added lines
// in it. Every context and removed line must match original at the exact
// position.
func (f File) Apply(original []byte) (content []byte, added []int, err error) {
	if f.Kind != Modify {
		return nil, nil, invalid("%s: a %s cannot be applied", clip(f.Path), f.Kind)
	}
	old := splitLines(string(original))
	var out []string
	next := 0 // index in old of the first line not copied yet
	for _, h := range f.Hunks {
		start := h.oldFirst() - 1
		if start < next || start+h.OldLines > len(old) {
			return nil, nil, invalid("%s: hunk at line %d is outside the file", clip(f.Path), h.OldStart)
		}
		out = append(out, old[next:start]...)
		next = start
		for _, l := range h.Lines {
			if l.Op != '+' {
				if old[next] != l.Text {
					return nil, nil, invalid("%s: line %d does not match the file", clip(f.Path), next+1)
				}
				next++
			}
			if l.Op != '-' {
				out = append(out, l.Text)
			}
			if l.Op == '+' {
				added = append(added, len(out))
			}
		}
	}
	out = append(out, old[next:]...)
	for i, l := range out {
		if i < len(out)-1 && !strings.HasSuffix(l, "\n") {
			return nil, nil, invalid("%s: line %d has no newline but is not the last", clip(f.Path), i+1)
		}
	}
	result := strings.Join(out, "")
	if result == string(original) {
		return nil, nil, invalid("%s: the patch changes nothing", clip(f.Path))
	}
	return []byte(result), added, nil
}

func splitLines(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// ReadOriginal reads the file a diff refers to. The name must be spelled exactly
// as in the directory, because on a case-insensitive disk "a_TEST.go" would open
// "a_test.go". Symbolic links are refused in every part of the path. Errors match
// verify.ErrPatchInvalid.
func ReadOriginal(fsys fs.FS, name string) ([]byte, error) {
	if !fs.ValidPath(name) || name == "." || strings.Contains(name, `\`) {
		return nil, invalid("path %q is not allowed", clip(name))
	}
	dir := "."
	parts := strings.Split(name, "/")
	for i, part := range parts {
		entry, err := findEntry(fsys, dir, part)
		if err != nil {
			return nil, invalid("%s: %v", clip(name), err)
		}
		last := i == len(parts)-1
		if (last && !entry.Type().IsRegular()) || (!last && !entry.IsDir()) {
			return nil, invalid("%s is not a regular file", clip(name))
		}
		dir = path.Join(dir, part)
	}
	content, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, invalid("%s: %v", clip(name), err)
	}
	return content, nil
}

func findEntry(fsys fs.FS, dir, name string) (fs.DirEntry, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Name() == name {
			return e, nil
		}
	}
	return nil, fs.ErrNotExist
}

func clip(s string) string {
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}
