package finding

import "regexp"

// closure matches what the compiler adds to the name of a function for the
// functions without a name inside it, such as .func1, .1, .gowrap2 and -range1.
var closure = regexp.MustCompile(`(\.(func|gowrap|deferwrap)?\d+|-range\d+)+$`)

// Enclosing returns the declared function that has the closure with this name, or
// the same name when it is not a closure. A symbol called func1 is only a closure
// when something in its package is before it.
func Enclosing(function string) string {
	at := closure.FindStringIndex(function)
	if at == nil {
		return function
	}
	outer := function[:at[0]]
	// Only the package is left: "example.com/a/b" has no symbol after the slash.
	for i := len(outer) - 1; i >= 0 && outer[i] != '/'; i-- {
		if outer[i] == '.' {
			return outer
		}
	}
	return function
}
