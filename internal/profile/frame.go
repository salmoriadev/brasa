package profile

import (
	"net/url"
	"regexp"
	"strings"

	pprof "github.com/google/pprof/profile"
)

// Unknown is the function name of a frame without a symbol.
const Unknown = "?"

// Frame is one normalized function call.
type Frame struct {
	// Function is the qualified name without addresses, closure suffixes and
	// generic arguments: "example.com/app/store.(*DB).Get". A dot in the last
	// element of the import path stays escaped as "%2e", as the linker writes
	// it, because otherwise the end of the path would be ambiguous.
	Function string
	// Package is the import path, without escapes. Empty when the name has
	// none, as in assembly, C and compiler-generated functions.
	Package string
	// Symbol is Function without the package: "(*DB).Get".
	Symbol string
	// Suffix is what normalization removed to reach the declared function:
	// ".func1.2", ".gowrap1", "-range1", "-fm". Empty for the function itself.
	Suffix string
	File   string
	Line   int64
}

// Closure reports whether the frame runs a function literal written inside
// Function, instead of the body of Function.
func (f Frame) Closure() bool { return strings.Contains(f.Suffix, ".func") }

// Initializer reports whether the frame is package initialization. A closure
// created by an initializer is not: it may run at any time later.
func (f Frame) Initializer() bool {
	if f.Package == "runtime" && strings.HasPrefix(f.Symbol, "doInit") {
		return true
	}
	return f.Package != "" && f.Suffix == "" && initSymbol.MatchString(f.Symbol)
}

var (
	initSymbol  = regexp.MustCompile(`^init(\.\d+)?$`)
	offset      = regexp.MustCompile(`\+0x[0-9a-fA-F]+$`)
	address     = regexp.MustCompile(`^(0x)?[0-9a-fA-F]{6,}$`)
	closurePart = regexp.MustCompile(`^(func|gowrap|deferwrap)\d+$`)
	numberPart  = regexp.MustCompile(`^\d+$`)
	tailPart    = regexp.MustCompile(`(-range\d+|-fm)+$`)
)

// ParseName normalizes a function name taken from a profile. File and Line are
// left empty.
func ParseName(raw string) Frame {
	name := removeBrackets(offset.ReplaceAllString(strings.TrimSpace(raw), ""))
	if name == "" || address.MatchString(name) {
		return Frame{Function: Unknown, Symbol: Unknown}
	}
	if strings.HasPrefix(name, "type:") || strings.HasPrefix(name, "go:") {
		return Frame{Function: name, Symbol: name}
	}
	// The package ends at the first dot after the last slash.
	slash := strings.LastIndexByte(name, '/') + 1
	dot := strings.IndexByte(name[slash:], '.')
	if dot <= 0 {
		return Frame{Function: name, Symbol: name}
	}
	pkg := unescape(name[:slash+dot])
	symbol, suffix := trimClosures(name[slash+dot+1:])
	return Frame{
		Function: escape(pkg) + "." + symbol,
		Package:  pkg,
		Symbol:   symbol,
		Suffix:   suffix,
	}
}

// removeBrackets drops generic arguments, which may nest and contain import
// paths. An unbalanced bracket drops the rest of the name.
func removeBrackets(name string) string {
	if !strings.Contains(name, "[") {
		return name
	}
	var b strings.Builder
	depth := 0
	for _, r := range name {
		switch {
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// unescape undoes the linker's escaping of an import path. Go 1.27 escapes the
// path twice in the name of some closures ("yaml%252ev3.Load.func1"), so it
// repeats until nothing changes. A module path cannot contain a real "%".
func unescape(pkg string) string {
	for strings.Contains(pkg, "%") {
		next, err := url.PathUnescape(pkg)
		if err != nil || next == pkg {
			break
		}
		pkg = next
	}
	return pkg
}

func escape(pkg string) string {
	slash := strings.LastIndexByte(pkg, '/') + 1
	return pkg[:slash] + strings.ReplaceAll(pkg[slash:], ".", "%2e")
}

// trimClosures removes compiler-made parts anywhere in the symbol. They also
// show up in the middle, when a function that contains a closure is inlined:
// "Outer.func1.Inner.func2". The number in "init.0" is kept, because it tells
// one init function from another.
func trimClosures(symbol string) (kept, removed string) {
	var keep []string
	var cut strings.Builder
	afterClosure := false
	for i, part := range strings.Split(symbol, ".") {
		tail := tailPart.FindString(part)
		part = strings.TrimSuffix(part, tail)
		// A method can really be called func1. With a pointer receiver there
		// is no doubt, because a receiver alone is not a function.
		method := i == 1 && strings.HasPrefix(symbol, "(")
		closure := i > 0 && !method && closurePart.MatchString(part)
		switch {
		case closure, afterClosure && numberPart.MatchString(part):
			cut.WriteString("." + part)
			afterClosure = true
		case part == "" && i > 0: // "glob..func1", used by older versions of Go
		default:
			keep = append(keep, part)
			afterClosure = false
		}
		cut.WriteString(tail)
	}
	return strings.Join(keep, "."), cut.String()
}

// Stack returns the frames of a sample, leaf first, with inlined calls as
// frames of their own.
func Stack(s *pprof.Sample) []Frame {
	return stackOf(s, map[*pprof.Function]Frame{})
}

func stackOf(s *pprof.Sample, names map[*pprof.Function]Frame) []Frame {
	stack := make([]Frame, 0, len(s.Location))
	for _, loc := range s.Location {
		if loc == nil || len(loc.Line) == 0 {
			stack = append(stack, ParseName(""))
			continue
		}
		// Within a location, the innermost inlined call comes first.
		for _, line := range loc.Line {
			if line.Function == nil {
				stack = append(stack, ParseName(""))
				continue
			}
			frame, ok := names[line.Function]
			if !ok {
				frame = ParseName(line.Function.Name)
				frame.File = strings.ReplaceAll(line.Function.Filename, `\`, "/")
				names[line.Function] = frame
			}
			frame.Line = line.Line
			stack = append(stack, frame)
		}
	}
	return stack
}
