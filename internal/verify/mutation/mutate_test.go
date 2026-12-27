package mutation

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope"
)

func allLines(src string) []int {
	var lines []int
	for i := range strings.Count(src, "\n") + 1 {
		lines = append(lines, i+1)
	}
	return lines
}

func describe(mutants []mutant) []string {
	var all []string
	for _, m := range mutants {
		all = append(all, fmt.Sprintf("%d: %s", m.Line, m.Description))
	}
	return all
}

func TestMutateOperators(t *testing.T) {
	tests := []struct {
		name, body string
		want       []string
	}{
		{"comparison in a condition", "if a == b {\n}", []string{
			"4: condition is always false", "4: condition is always true", "4: == replaced with !=",
		}},
		{"boundaries", "_ = a < b\n_ = a <= b\n_ = a > b\n_ = a >= b\n_ = a != b", []string{
			"4: < replaced with <=", "5: <= replaced with <", "6: > replaced with >=", "7: >= replaced with >", "8: != replaced with ==",
		}},
		{"logic", "_ = p && q\n_ = p || q", []string{"4: && replaced with ||", "5: || replaced with &&"}},
		{"arithmetic", "_ = a + b\n_ = a - b\n_ = a * b\n_ = a / b\n_ = a % b", []string{
			"4: + replaced with -", "5: - replaced with +", "6: * replaced with /", "7: / replaced with *", "8: % replaced with *",
		}},
		{"loop conditions are never always true", "for p {\n}\nfor {\n}", []string{"4: condition is always false"}},
		{"the step of a loop stays", "for ; ; a++ {\n}", nil},
		{"statements", "f(a)\na = b\na += b\na++\n", []string{
			"4: statement removed", "5: statement removed", "6: statement removed", "7: statement removed",
		}},
		{"statements in cases", "switch {\ncase p:\nf(a)\ndefault:\na = b\n}", []string{"6: statement removed", "8: statement removed"}},
		{"declarations and blank assignments stay", "c := a\n_ = c\nvar d int\n_ = d", nil},
		{"capacity hints stay", "s.Grow(a)", nil},
		{"text", "_ = \"x\"\n_ = `y`\n_ = \"\"\n_ = 'z'\n_ = 1", []string{"4: string literal emptied", "5: string literal emptied"}},
		{"text is added, never subtracted", "_ = \"x\" + t", []string{"4: string literal emptied"}},
		{"tags stay", "type v struct {\nA int `json:\"a\"`\n}", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "package p\nimport \"fmt\"\nfunc g() {\n" + tt.body + "\n}\n"
			mutants, err := mutate("p.go", []byte(src), allLines(src))
			if err != nil {
				t.Fatal(err)
			}
			if got := describe(mutants); !slices.Equal(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
			for _, m := range mutants {
				if _, err := parser.ParseFile(token.NewFileSet(), "", m.content, 0); err != nil {
					t.Errorf("%s does not parse: %v\n%s", m.Description, err, m.content)
				}
			}
		})
	}
}

func TestMutateNeedsTheWholeNodeInTheChangedLines(t *testing.T) {
	const src = "package p\n\nfunc g() {\n\tf(\n\t\t\"a\",\n\t\t\"b\",\n\t)\n\tif p &&\n\t\tq {\n\t}\n}\n"
	for _, tt := range []struct {
		changed []int
		want    []string
	}{
		{nil, nil},
		{[]int{5}, []string{"5: string literal emptied"}},
		{[]int{4, 5, 7}, []string{"5: string literal emptied"}},
		{[]int{4, 5, 6, 7}, []string{"4: statement removed", "5: string literal emptied", "6: string literal emptied"}},
		{[]int{8}, []string{"8: && replaced with ||"}},
	} {
		mutants, err := mutate("p.go", []byte(src), tt.changed)
		if err != nil {
			t.Fatal(err)
		}
		if got := describe(mutants); !slices.Equal(got, tt.want) {
			t.Errorf("changed %v: got %q, want %q", tt.changed, got, tt.want)
		}
	}
}

func TestMutateIgnoresLineComments(t *testing.T) {
	const src = "package p\n\nfunc g() {\n//line other.go:100\n\ta++\n}\n"
	mutants, err := mutate("p.go", []byte(src), []int{5})
	if err != nil || len(mutants) != 1 || mutants[0].Line != 5 || mutants[0].File != "p.go" {
		t.Errorf("got %+v, %v", mutants, err)
	}
}

// The real patches: a mutant may differ from the patched file only in lines that
// the patch changed.
func TestMutantsStayInChangedLinesOfTheSuite(t *testing.T) {
	total := 0
	for _, c := range loadCases(t) {
		if slices.Contains(scopeReasons, c.ExpectedReason) {
			continue
		}
		decision := scope.Checker{}.Check(c.patch(), os.DirFS(c.moduleRoot()))
		contents, err := applyPatch(c)
		if err != nil {
			t.Fatal(err)
		}
		for name, changed := range decision.Changed {
			mutants, err := mutate(name, contents[name], changed)
			if err != nil {
				t.Fatal(err)
			}
			before := strings.Split(string(contents[name]), "\n")
			for _, m := range mutants {
				total++
				after := strings.Split(string(m.content), "\n")
				// Emptying a literal of several lines may remove lines.
				if len(after) != len(before) {
					t.Errorf("%s: %s at line %d changed the number of lines", c.name, m.Description, m.Line)
					continue
				}
				differs := 0
				for i := range before {
					if before[i] == after[i] {
						continue
					}
					differs++
					if !slices.Contains(changed, i+1) {
						t.Errorf("%s: %s at line %d touches line %d, which did not change", c.name, m.Description, m.Line, i+1)
					}
				}
				if differs == 0 {
					t.Errorf("%s: %s at line %d changes nothing", c.name, m.Description, m.Line)
				}
			}
		}
	}
	if total == 0 {
		t.Error("the suite produced no mutant")
	}
}

func TestPick(t *testing.T) {
	var all []mutant
	for i := range 10 {
		all = append(all, mutant{Mutant: verify.Mutant{Line: i}})
	}
	lines := func(mutants []mutant) []int {
		var got []int
		for _, m := range mutants {
			got = append(got, m.Line)
		}
		return got
	}
	if got, want := lines(pick(all, 4)), []int{0, 2, 5, 7}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := lines(pick(all, 10)); !slices.Equal(got, lines(all)) {
		t.Errorf("got %v, want all", got)
	}
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
