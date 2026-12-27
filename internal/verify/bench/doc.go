// Package bench compares two versions of a package with its own benchmarks.
package bench

import (
	_ "golang.org/x/perf/benchmath" // keeps the dependency in go.mod until the comparator uses it
)
