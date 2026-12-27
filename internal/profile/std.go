package profile

import "strings"

// standardRoots are the first path elements of "go list std" in Go 1.27, plus
// "simd", which exists behind an experiment. A test compares the list with the
// toolchain in use.
//
// The first element without a dot, which the go command uses to recognize the
// standard library, is not enough here: "module shop" is valid and common in
// services.
var standardRoots = func() map[string]bool {
	roots := map[string]bool{}
	for _, root := range strings.Fields(`archive bufio bytes cmp compress container
		context crypto database debug embed encoding errors expvar flag fmt go hash
		html image index internal io iter log maps math mime net os path plugin
		reflect regexp runtime simd slices sort strconv strings structs sync syscall
		testing text time unicode unique unsafe uuid vendor weak`) {
		roots[root] = true
	}
	return roots
}()

// Standard reports whether the frame is code that a service owner cannot fix:
// the standard library or a function without a package (assembly, C, compiler
// generated, unknown). Package main is never part of it, nor is anything
// inside module, the module of the service, which may be empty.
func (f Frame) Standard(module string) bool {
	if f.Package == "" {
		return true
	}
	if f.Package == "main" || InModule(f.Package, module) {
		return false
	}
	root, _, _ := strings.Cut(f.Package, "/")
	return standardRoots[root]
}

// InModule reports whether the import path pkg is module or is inside it.
func InModule(pkg, module string) bool {
	return module != "" && (pkg == module || strings.HasPrefix(pkg, module+"/"))
}
