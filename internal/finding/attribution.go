package finding

import (
	"slices"
	"strings"

	"github.com/salmoriadev/brasa/internal/profile"
)

// Attribute returns the index of the function to fix: the first frame, from
// the leaf, that is not part of the standard library. It returns -1 when there
// is none. See profile.Frame.Standard for what counts as standard library.
func Attribute(stack []profile.Frame, module string) int {
	return slices.IndexFunc(stack, func(f profile.Frame) bool { return !f.Standard(module) })
}

// Excerpt returns the names that go into Finding.Stack.
//
// The caller passes the frames from the wasteful call to the function to fix,
// both included. Frames below the call are internals of the library and vary
// from sample to sample. Frames above the function are how the request got
// there: another HTTP router must not make it another finding.
//
// Only the first occurrence of each name is kept, so that the depth of a
// recursion does not matter either.
func Excerpt(frames []profile.Frame) []string {
	var names []string
	for _, f := range frames {
		if !slices.Contains(names, f.Function) {
			names = append(names, f.Function)
		}
	}
	return names
}

// OwnerModule returns the path of the module that contains the frame, or ""
// when it cannot be determined. service is the module of the service, which
// may be empty.
//
// A dependency is recognized by the version in its file path, as in
// ".../pkg/mod/github.com/x/y@v1.2.0/z.go". That is what gives a library the
// same fingerprint in every service. A vendored dependency has no version in
// the path, so its module stays unknown.
func OwnerModule(f profile.Frame, service string) string {
	if at := strings.Index(f.File, "@v"); at >= 0 {
		recorded := unescapeModule(f.File[:at])
		if f.Package == "main" {
			if _, module, ok := strings.Cut(recorded, "/pkg/mod/"); ok {
				return module
			}
			if !strings.HasPrefix(recorded, "/") {
				return recorded // built with -trimpath
			}
		}
		// The import path must confirm what the file path says.
		for module := f.Package; module != "" && f.Package != "main"; {
			if recorded == module || strings.HasSuffix(recorded, "/"+module) {
				return module
			}
			module = module[:max(strings.LastIndexByte(module, '/'), 0)]
		}
	}
	if f.Package == "main" || profile.InModule(f.Package, service) {
		return service
	}
	return ""
}

// unescapeModule undoes the escaping of the module cache, where "!a" is "A".
func unescapeModule(path string) string {
	parts := strings.Split(path, "!")
	for i, part := range parts[1:] {
		if part != "" {
			parts[i+1] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return strings.Join(parts, "")
}
