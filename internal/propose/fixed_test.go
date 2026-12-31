package propose

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

func TestFixed(t *testing.T) { testProposer(t, verify.AuthorFixed, Fixed{}) }

func TestFixedCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (Fixed{}).Propose(ctx, exampleRequest(finding.RuleRegexHot)); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// The fix must keep the behavior that the tests of the example check.
func TestFixedKeepsBehavior(t *testing.T) {
	t.Parallel()
	for _, rule := range []finding.RuleID{finding.RuleRegexHot, finding.RuleConcatLoop} {
		t.Run(string(rule), func(t *testing.T) {
			t.Parallel()
			req := exampleRequest(rule)
			after := checkProposal(t, verify.AuthorFixed, Fixed{}, req)
			dir := t.TempDir()
			if err := os.CopyFS(dir, req.Source); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, req.Finding.File), []byte(after), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "go", "test", "./...")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%v\n%s\n%s", err, out, after)
			}
		})
	}
}

func TestFixedOutput(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		rule     finding.RuleID
		function string
		line     int64
		src      string
		want     []string
		not      []string
	}{
		{
			name: "regex keeps comments and avoids used names", rule: finding.RuleRegexHot, function: "(*T).Do",
			src: `package main

import re "regexp"

const digits = "[0-9]+"

var doPattern int

type T struct{}

// Do is documented.
func (*T) Do(s string) (string, bool) {
	// The number.
	a := re.MustCompile("^" + digits) // compiled
	b := re.MustCompile(` + "`x`" + `)
	return a.FindString(s), b.MatchString(s)
}
`,
			want: []string{
				"var doPattern2 = re.MustCompile(\"^\" + digits)\n", "var doPattern3 = re.MustCompile(`x`)\n",
				"\t// The number.\n\ta := doPattern2 // compiled\n", "\n\n// Do is documented.\nfunc",
			},
		},
		{
			name: "builder with every form", rule: finding.RuleConcatLoop, function: "F",
			src: `package main

import "fmt"

func F(list []string) (string, error) {
	var s string
	for i, x := range list {
		switch {
		case i > 0:
			s = s + ", " + x
		default:
			s += x + fmt.Sprint(len(s))
		}
		if s == "stop" {
			return s, nil
		}
	}
	return s + "!", nil
}
`,
			want: []string{
				"import (\n\t\"fmt\"\n\t\"strings\"\n)\n", "\tvar s strings.Builder\n\tfor",
				"\t\t\ts.WriteString(\", \")\n\t\t\ts.WriteString(x)\n",
				"s.WriteString(x + fmt.Sprint(len(s.String())))", `if s.String() == "stop"`,
				"return s.String(), nil", `return s.String() + "!", nil`,
			},
		},
		{
			name: "the line picks the string", rule: finding.RuleConcatLoop, function: "F", line: 11,
			src: `package main

import "strings"

func F(rows [][]string) string {
	out := strings.ToUpper("x")
	out2 := string([]byte{'a'})
	for _, row := range rows {
		for _, cell := range row {
			out2 += cell
			out2 += cell; out2 += "|"
		}
		out2 += "\n"
	}
	return out + out2
}
`,
			want: []string{"var out2 strings.Builder\n\tout2.WriteString(string([]byte{'a'}))\n", "return out + out2.String()"},
			not:  []string{"out.WriteString"},
		},
		{
			name: "return writes once", rule: finding.RuleConcatLoop, function: "F",
			src: `package main

import "strings"

func F(rows []string) string {
	s := "a"
	for _, r := range rows {
		s += r
	}
	return s + strings.ToLower("b") + "c"
}
`,
			want: []string{"\ts.WriteString(strings.ToLower(\"b\"))\n\ts.WriteString(\"c\")\n\treturn s.String()\n"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := oneFile(test.rule, test.function, test.src)
			req.Finding.Line = test.line
			got := checkProposal(t, verify.AuthorFixed, Fixed{}, req)
			for _, want := range test.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in\n%s", want, got)
				}
			}
			for _, not := range test.not {
				if strings.Contains(got, not) {
					t.Errorf("unexpected %q in\n%s", not, got)
				}
			}
		})
	}
}

// When it is not sure, it must not guess.
func TestFixedUnsure(t *testing.T) {
	t.Parallel()
	regex := map[string]string{
		"dynamic pattern":    `func F(s string) bool { return regexp.MustCompile(s).MatchString(s) }`,
		"local constant":     `func F(s string) bool { const p = "x"; return regexp.MustCompile(p).MatchString(s) }`,
		"invalid pattern":    `func F(s string) bool { return regexp.MustCompile("(").MatchString(s) }`,
		"changes the regexp": `func F(s string) bool { r := regexp.MustCompile("x"); r.Longest(); return r.MatchString(s) }`,
		"method value":       `func F(s string) bool { r := regexp.MustCompile("x"); f := r.Longest; f(); return r.MatchString(s) }`,
		"escapes":            `func F(s string) *regexp.Regexp { return regexp.MustCompile("x") }`,
		"reassigned":         `func F(s string) bool { r := regexp.MustCompile("x"); r = nil; return r.MatchString(s) }`,
		"another function":   `func F(s string) bool { ok, _ := regexp.MatchString("x", s); return ok }`,
		"both":               `func F(s string) bool { ok, _ := regexp.MatchString("x", s); return ok && regexp.MustCompile("y").MatchString(s) }`,
		"shadowed package":   `type fake struct{}; func (fake) MustCompile(string) fake { return fake{} }; func (fake) MatchString(string) bool { return true }; func F(s string) bool { regexp := fake{}; return regexp.MustCompile("x").MatchString(s) }; var _ = regexp.MustCompile`,
	}
	for name, src := range regex {
		req := oneFile(finding.RuleRegexHot, "F", "package main\n\nimport \"regexp\"\n\n"+src+"\n")
		wantUnsupported(t, name, req)
	}

	concat := map[string]string{
		"no loop":         `s := ""; s += x; return s`,
		"new each time":   `for range n { s := "a"; s += x; _ = s }; return ""`,
		"parameter":       `for range n { x += "a" }; return x`,
		"prepend":         `s := ""; for range n { s = x + s }; return s`,
		"reset":           `s := ""; for range n { s += x; if n > 3 { s = "" } }; return s`,
		"address":         `s := ""; p := &s; for range n { s += x }; return *p`,
		"closure":         `s := ""; f := func() string { return s }; for range n { s += x }; return f()`,
		"in a closure":    `s := ""; f := func() { s += x }; for range n { f() }; return s`,
		"two variables":   `s, t := "", ""; for range n { s += x }; return s + t`,
		"named type":      `type S string; var s S; for range n { s += S(x) }; return string(s)`,
		"number":          `s := 0; for range n { s += n }; return string(rune(s))`,
		"for header":      `for s := ""; len(s) < n; s += x { _ = s }; return ""`,
		"two strings":     `s := ""; r := ""; for range n { s += x; r += x }; return s + r`,
		"range assigns":   `s := ""; for range n { s += x; for _, s = range []string{x} { } }; return s`,
		"shadowed import": `strings := 1; _ = strings; s := ""; for range n { s += x }; return s`,
		"comment inside":  `s := ""; for range n { s += x /* why */ + x }; return s`,
	}
	for name, body := range concat {
		wantUnsupported(t, name, oneFile(finding.RuleConcatLoop, "F", "package main\n\nfunc F(x string, n int) string { "+body+" }\n"))
	}

	hot := oneFile(finding.RuleRegexHot, "Valid", plainRegex)
	hot.Finding.Stack = []string{"regexp.Compile", "regexp.MatchString", "main.Valid"}
	wantUnsupported(t, "hot call is another", hot)

	test := oneFile(finding.RuleRegexHot, "Valid", plainRegex)
	test.Source = fstest.MapFS{"main_test.go": {Data: []byte(plainRegex)}}
	test.Finding.File = "main_test.go"
	wantUnsupported(t, "test file", test)

	directive := strings.Replace(plainRegex, "// Valid", "//go:generate true\n\n// Valid", 1)
	wantUnsupported(t, "directive before", oneFile(finding.RuleRegexHot, "Valid", directive))
}

// The profile names the closure, and the fix goes in the function around it.
func TestFixedInAClosure(t *testing.T) {
	src := "package main\n\nimport \"regexp\"\n\nfunc F() func(string) bool {\n" +
		"\treturn func(s string) bool { return regexp.MustCompile(`^a+$`).MatchString(s) }\n}\n"
	for _, name := range []string{"F.func1", "F.1"} {
		p, err := Fixed{}.Propose(t.Context(), oneFile(finding.RuleRegexHot, name, src))
		if err != nil || !strings.Contains(p.Patch.Diff, "+var fPattern = regexp.MustCompile(`^a+$`)") {
			t.Errorf("%s: err = %v\n%s", name, err, p.Patch.Diff)
		}
	}
	wantUnsupported(t, "closure of another function", oneFile(finding.RuleRegexHot, "G.func1", src))
}

func wantUnsupported(t *testing.T, name string, req Request) {
	t.Helper()
	if p, err := (Fixed{}).Propose(t.Context(), req); !errors.Is(err, ErrUnsupported) {
		t.Errorf("%s: err = %v, want ErrUnsupported\n%s", name, err, p.Patch.Diff)
	}
}

func FuzzUnified(f *testing.F) {
	f.Add("a\nb\nc\n", "a\nx\nc")
	f.Add("", "a\n")
	f.Add("a", "")
	f.Add("1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n", "0\n1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n12\n")
	f.Add("a\nb\na\nb\nb\na\n", "b\na\nb\na\na\nb\n")
	f.Fuzz(func(t *testing.T, before, after string) {
		text, err := unified("f.go", before, after)
		if before == after {
			if err == nil {
				t.Fatal("equal files have a diff")
			}
			return
		}
		if err != nil {
			t.Skip(err)
		}
		files, err := diff.Parse(text)
		if err != nil {
			t.Fatalf("%v\n%s", err, text)
		}
		got, _, err := files[0].Apply([]byte(before))
		if err != nil || string(got) != after {
			t.Fatalf("%v: got %q, want %q\n%s", err, got, after, text)
		}
	})
}
