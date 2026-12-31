package github

import (
	"fmt"
	"strings"

	"github.com/salmoriadev/brasa/internal/verify"
)

func checkTestPackages(p *verify.TestPackages, prior error) error {
	if prior != nil {
		return prior
	}
	if p == nil || len(p.Tested) == 0 || p.Excluded == nil || p.ExcludedCount != len(p.Excluded) {
		return fmt.Errorf("%w: missing or inconsistent test package lists", ErrNotAccepted)
	}
	seen := map[string]bool{}
	for _, group := range [][]string{p.Tested, p.Excluded} {
		for _, name := range group {
			if strings.TrimSpace(name) == "" || seen[name] {
				return fmt.Errorf("%w: empty or repeated test package", ErrNotAccepted)
			}
			seen[name] = true
		}
	}
	return nil
}

func writeTestPackages(b *strings.Builder, p *verify.TestPackages) {
	if p == nil {
		return
	}
	b.WriteString("All test packages compiled. The race runs covered the following selection only, including packages with no test files.\n\n")
	write := func(label string, names []string) {
		fmt.Fprintf(b, "- **%s (%d)**", label, len(names))
		for _, name := range names[:min(len(names), 10)] {
			b.WriteString(" " + code(name, 100))
		}
		if more := len(names) - 10; more > 0 {
			fmt.Fprintf(b, " and %d more", more)
		}
		b.WriteString("\n")
	}
	write("Tested", p.Tested)
	write("Excluded", p.Excluded)
	b.WriteString("\nTests that run a binary or read source files without importing the changed package can be missed. Mutation checks use only the changed package.\n\n")
}
