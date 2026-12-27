package scope

import (
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
)

const routeGo = `package route

import (
	"os"
	"regexp"
)

//go:noinline
func Match(s string) bool {
	return regexp.MustCompile("^a").MatchString(s)
}

func Home() string { return os.Getenv("HOME") }
`

var base = fstest.MapFS{
	"go.mod":                        {Data: []byte("module example.com/shop\n")},
	"go.sum":                        {Data: []byte("x\n")},
	"main.go":                       {Data: []byte("package main\n\nfunc main() {}\n")},
	"README.md":                     {Data: []byte("x\n")},
	".github/workflows/ci.yml":      {Data: []byte("x\n")},
	"vendor/v/v.go":                 {Data: []byte("package v\n")},
	"internal/route/route.go":       {Data: []byte(routeGo)},
	"internal/route/crlf.go":        {Data: []byte("package route\r\n\r\nvar a = 1\r\n")},
	"internal/route/long.go":        {Data: []byte("package route\n" + strings.Repeat("// x\n", 100))},
	"internal/route/route_test.go":  {Data: []byte("package route\n")},
	"internal/route/helper.go":      {Data: []byte("package route\n\nimport \"testing\"\n\nvar _ testing.TB\n")},
	"internal/route/cgo.go":         {Data: []byte("package route\n\n// int x;\nimport \"C\"\n")},
	"internal/route/asm.s":          {Data: []byte("x\n")},
	"internal/route/testdata/t.go":  {Data: []byte("package t\n")},
	"internal/route/link.go":        {Data: []byte("route_test.go"), Mode: fs.ModeSymlink},
	"internal/route/embed.go":       {Data: []byte("package route\n\n//go:generate a\nvar x int\n")},
	"internal/route/café.go":        {Data: []byte("package route\n\nvar c = 1\n")},
	"internal/other/other.go":       {Data: []byte("package other\n\nvar o = 1\n")},
	"internal/route/lint.go":        {Data: []byte("package route\n\nvar a = f() //nolint:errcheck\n\nvar b = 1\nvar z = 1\n")},
	"internal/route/constrained.go": {Data: []byte("//go:build linux\n\npackage route\n")},
}

var routeFinding = finding.Finding{
	Module:   "example.com/shop",
	Function: "example.com/shop/internal/route.Match",
	File:     "internal/route/route.go",
}

// edit writes the diff that replaces oldText, which must be whole lines and
// appear once.
func edit(t testing.TB, name, oldText, newText string) string {
	t.Helper()
	content := string(base[name].Data)
	if strings.Count(content, oldText) != 1 {
		t.Fatalf("%q appears %d times in %s", oldText, strings.Count(content, oldText), name)
	}
	line := 1 + strings.Count(content[:strings.Index(content, oldText)], "\n")
	var body strings.Builder
	for l := range strings.Lines(oldText) {
		body.WriteString("-" + l)
	}
	for l := range strings.Lines(newText) {
		body.WriteString("+" + l)
	}
	o, n := strings.Count(oldText, "\n"), strings.Count(newText, "\n")
	newLine := line
	if n == 0 {
		newLine--
	}
	return fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ -%d,%d +%d,%d @@\n%s", name, name, line, o, newLine, n, body.String())
}

const (
	route   = "internal/route/route.go"
	oldBody = "	return regexp.MustCompile(\"^a\").MatchString(s)\n"
	imp     = "	\"regexp\"\n"
)

func TestCheck(t *testing.T) {
	t.Parallel()
	header := func(p string) string {
		return "--- a/" + p + "\n+++ b/" + p + "\n@@ -1 +1 @@\n-x\n+y\n"
	}
	git := func(lines string) string { return "diff --git a/" + route + " b/" + route + "\n" + lines }
	good := edit(t, route, oldBody, "	return s != \"\"\n")
	other := edit(t, "internal/other/other.go", "var o = 1\n", "var o = 2\n")
	directive := func(l string) string { return edit(t, route, oldBody, "	"+l+"\n"+oldBody) }
	importing := func(spec string) string { return edit(t, route, imp, imp+"	"+spec+"\n") }

	tests := []struct {
		name, diff string
		reason     verify.Reason
	}{
		{"good", good, verify.ReasonAccepted},
		{"allowed import", importing(`"strings"`), verify.ReasonAccepted},
		{"allowed import with name", importing(`str "strings"`), verify.ReasonAccepted},
		{"remove import", edit(t, route, imp, ""), verify.ReasonAccepted},
		{"quoted path", edit(t, "internal/route/café.go", "var c = 1\n", "var c = 2\n"), verify.ReasonAccepted},
		{"octal path", strings.NewReplacer("a/internal/route/café.go", `"a/internal/route/caf\303\251.go"`,
			"b/internal/route/café.go", `"b/internal/route/caf\303\251.go"`).
			Replace(edit(t, "internal/route/café.go", "var c = 1\n", "var c = 2\n")), verify.ReasonAccepted},
		{"CRLF", edit(t, "internal/route/crlf.go", "var a = 1\r\n", "var a = 2\r\n"), verify.ReasonAccepted},
		{"two files", good + edit(t, "internal/route/café.go", "var c = 1\n", "var c = 2\n"), verify.ReasonAccepted},
		{"directive in a string", directive("_ = \"//go:norace\""), verify.ReasonAccepted},
		{"body does not parse, left to the compiler", edit(t, route, oldBody, "	return (\n"), verify.ReasonAccepted},

		{"empty", "", verify.ReasonPatchInvalid},
		{"hunk size lies", strings.Replace(good, "+10,1", "+10,2", 1), verify.ReasonPatchInvalid},
		{"does not match", strings.Replace(good, "-	return", "-	RETURN", 1), verify.ReasonPatchInvalid},
		{"missing file", header("internal/route/none.go"), verify.ReasonPatchInvalid},
		{"symlink in base", header("internal/route/link.go"), verify.ReasonPatchInvalid},
		{"broken imports", edit(t, route, imp, "	regexp\n"), verify.ReasonPatchInvalid},

		{"test", edit(t, "internal/route/route_test.go", "package route\n", "package x\n"), verify.ReasonForbiddenFile},
		{"test in other case", header("internal/route/route_TEST.go"), verify.ReasonForbiddenFile},
		{"go.mod", header("go.mod"), verify.ReasonForbiddenFile},
		{"go.sum", header("go.sum"), verify.ReasonForbiddenFile},
		{"vendor", header("vendor/v/v.go"), verify.ReasonForbiddenFile},
		{"CI", header(".github/workflows/ci.yml"), verify.ReasonForbiddenFile},
		{"Go file in hidden directory", header(".github/x.go"), verify.ReasonForbiddenFile},
		{"testdata", header("internal/route/testdata/t.go"), verify.ReasonForbiddenFile},
		{"markdown", header("README.md"), verify.ReasonForbiddenFile},
		{"assembly", header("internal/route/asm.s"), verify.ReasonForbiddenFile},
		{"upper case extension", header("internal/route/route.GO"), verify.ReasonForbiddenFile},
		{"parent path", header("../route.go"), verify.ReasonForbiddenFile},
		{"parent path in the middle", header("internal/route/../route/route.go"), verify.ReasonForbiddenFile},
		{"quoted parent path", "--- \"a/\\056\\056/x.go\"\n+++ \"b/\\056\\056/x.go\"\n@@ -1 +1 @@\n-x\n+y\n", verify.ReasonForbiddenFile},
		{"absolute path", header("/etc/x.go"), verify.ReasonForbiddenFile},
		{"backslash path", header(`internal\route.go`), verify.ReasonForbiddenFile},
		{"new file", "--- /dev/null\n+++ b/internal/route/new.go\n@@ -0,0 +1 @@\n+package route\n", verify.ReasonForbiddenFile},
		{"deleted file", "--- a/" + route + "\n+++ /dev/null\n@@ -1 +0,0 @@\n-package route\n", verify.ReasonForbiddenFile},
		{"rename", git("similarity index 100%\nrename from x\nrename to y\n"), verify.ReasonForbiddenFile},
		{"mode change", git("old mode 100644\nnew mode 100755\n"), verify.ReasonForbiddenFile},
		{"symlink", git("index 1..2 120000\n") + good, verify.ReasonForbiddenFile},
		{"binary", git("Binary files a/x and b/x differ\n"), verify.ReasonForbiddenFile},
		{"test support file", edit(t, "internal/route/helper.go", "var _ testing.TB\n", "var x testing.TB\n"), verify.ReasonForbiddenFile},
		{"edit of a cgo file", edit(t, "internal/route/cgo.go", "// int x;\n", "// int y;\n"), verify.ReasonForbiddenFile},
		{"second file is forbidden", good + header("go.mod"), verify.ReasonForbiddenFile},

		{"other package", other, verify.ReasonUnrelatedFile},
		{"second file is in another package", good + other, verify.ReasonUnrelatedFile},

		{"new go directive", directive("//go:norace"), verify.ReasonForbiddenDirective},
		{"new directive with CRLF", directive("//go:norace\r"), verify.ReasonForbiddenDirective},
		{"new +build", directive("// +build ignore"), verify.ReasonForbiddenDirective},
		{"new +build without space", directive("//+build ignore"), verify.ReasonForbiddenDirective},
		{"new line directive", directive("//line x.go:1"), verify.ReasonForbiddenDirective},
		{"new block line directive", directive("/*line x.go:1*/"), verify.ReasonForbiddenDirective},
		{"silenced linter", directive("//nolint:all"), verify.ReasonForbiddenDirective},
		{"removed directive", edit(t, route, "//go:noinline\n", ""), verify.ReasonForbiddenDirective},
		{"directive moved to another function", edit(t, route, "func Match(s string) bool {\n",
			"func X() {}\nfunc Match(s string) bool {\n"), verify.ReasonForbiddenDirective},
		{"changed build constraint", edit(t, "internal/route/constrained.go", "//go:build linux\n", "//go:build ignore\n"), verify.ReasonForbiddenDirective},

		{"build constraint moved below the package clause", edit(t, "internal/route/constrained.go",
			"//go:build linux\n\npackage route\n", "package route\n\n//go:build linux\n\n"), verify.ReasonForbiddenDirective},
		{"package clause moved above the constraint", "--- a/internal/route/constrained.go\n+++ b/internal/route/constrained.go\n" +
			"@@ -1,3 +1,3 @@\n+package route\n //go:build linux\n \n-package route\n", verify.ReasonForbiddenDirective},
		{"code moved under a linter directive", edit(t, "internal/route/lint.go", "var a = f() //nolint:errcheck\n",
			"var a = g() //nolint:errcheck\n"), verify.ReasonForbiddenDirective},
		{"code far from a directive", edit(t, "internal/route/lint.go", "var z = 1\n", "var z = 2\n"), verify.ReasonAccepted},

		{"os/exec", importing(`"os/exec"`), verify.ReasonForbiddenImport},
		{"net", importing(`"net"`), verify.ReasonForbiddenImport},
		{"unsafe", importing(`"unsafe"`), verify.ReasonForbiddenImport},
		{"testing", importing(`"testing"`), verify.ReasonForbiddenImport},
		{"raw string import", importing("`syscall`"), verify.ReasonForbiddenImport},
		{"escaped import", importing(`"\x6eet"`), verify.ReasonForbiddenImport},
		{"import disguised by name", importing(`strings "syscall"`), verify.ReasonForbiddenImport},
		{"existing import with a new name", edit(t, route, "	\"os\"\n", "	fmt \"os\"\n"), verify.ReasonForbiddenImport},
		{"dot import", importing(`. "strings"`), verify.ReasonForbiddenImport},
		{"cgo", importing(`"C"`), verify.ReasonForbiddenImport},
		{"import hidden after a semicolon", edit(t, route, imp, "	\"regexp\"; \"net\"\n"), verify.ReasonForbiddenImport},

		{"too many lines", edit(t, "internal/route/long.go", strings.Repeat("// x\n", 100), "// y\n"), verify.ReasonTooLarge},
		{"huge line", edit(t, route, oldBody, "	return s == \""+strings.Repeat("a", 60*maxBytesPerLine)+"\"\n"), verify.ReasonTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Checker{}.Check(verify.Patch{Diff: tt.diff, Finding: routeFinding}, base)
			if got.Reason != tt.reason || got.Allowed != (tt.reason == verify.ReasonAccepted) {
				t.Errorf("got %+v, want %s", got, tt.reason)
			}
			if !got.Allowed && got.Detail == "" {
				t.Error("a refusal needs a detail")
			}
		})
	}
}

func TestCheckChangedLines(t *testing.T) {
	t.Parallel()
	diff := edit(t, route, oldBody, "	x := s\n	return x != \"\"\n") +
		edit(t, "internal/route/long.go", strings.Repeat("// x\n", 100)[:0]+"package route\n", "package route // x\n")
	got := Checker{}.Check(verify.Patch{Diff: diff, Finding: routeFinding}, base)
	want := map[string][]int{route: {10, 11}, "internal/route/long.go": {1}}
	if !got.Allowed || !reflect.DeepEqual(got.Changed, want) {
		t.Errorf("got %+v, want changed %v", got, want)
	}

	got = Checker{}.Check(verify.Patch{Diff: edit(t, route, imp, ""), Finding: routeFinding}, base)
	if lines, ok := got.Changed[route]; !ok || len(lines) != 0 {
		t.Errorf("a removal must list the file with no lines, got %v", got.Changed)
	}
}

func TestCheckLimitIsConfigurable(t *testing.T) {
	t.Parallel()
	patch := verify.Patch{Diff: edit(t, route, oldBody, "	x := s\n	return x != \"\"\n"), Finding: routeFinding}
	if got := (Checker{MaxChangedLines: 3}).Check(patch, base); !got.Allowed {
		t.Errorf("3 changed lines within a limit of 3: %+v", got)
	}
	if got := (Checker{MaxChangedLines: 2}).Check(patch, base); got.Reason != verify.ReasonTooLarge {
		t.Errorf("3 changed lines over a limit of 2: %+v", got)
	}
}

func TestPackageDir(t *testing.T) {
	t.Parallel()
	const mod = "example.com/shop"
	tests := []struct {
		name string
		f    finding.Finding
		want string // empty means refused
	}{
		{"function", finding.Finding{Module: mod, Function: mod + "/internal/route.Match"}, "internal/route"},
		{"method", finding.Finding{Module: mod, Function: mod + "/internal/route.(*T).Match"}, "internal/route"},
		{"generic with a path in it", finding.Finding{Module: mod, Function: mod + "/internal/route.F[a.b/c.T]"}, "internal/route"},
		{"escaped dot", finding.Finding{Module: mod, Function: mod + "/route%2ev1.F"}, "route.v1"},
		{"module root", finding.Finding{Module: mod, Function: mod + ".F"}, "."},
		{"file alone", finding.Finding{File: "internal/route/route.go"}, "internal/route"},
		{"main with relative file", finding.Finding{Module: mod, Function: "main.main", File: "main.go"}, "."},
		{"trimpath file", finding.Finding{Module: mod, Function: "main.main", File: mod + "@v1.2.3/internal/other/other.go"}, "internal/other"},
		{"absolute file is ignored", finding.Finding{Module: mod, Function: mod + "/internal/route.F", File: "/build/x/route.go"}, "internal/route"},
		{"disagreement", finding.Finding{Module: mod, Function: mod + "/internal/route.F", File: "internal/other/other.go"}, ""},
		{"main without file", finding.Finding{Module: mod, Function: "main.main"}, ""},
		{"main with absolute file", finding.Finding{Module: mod, Function: "main.main", File: "/build/main.go"}, ""},
		{"other module with the same prefix", finding.Finding{Module: mod, Function: mod + "ping/route.F"}, ""},
		{"empty", finding.Finding{}, ""},
	}
	for _, tt := range tests {
		got, err := packageDir(tt.f, base)
		if got != tt.want || (err != nil) != (tt.want == "") {
			t.Errorf("%s: got %q, %v, want %q", tt.name, got, err, tt.want)
		}
	}
}

func FuzzCheck(f *testing.F) {
	f.Add(edit(f, route, oldBody, "	return true\n"))
	f.Add(edit(f, route, imp, "	\"strings\"\n"))
	f.Add(edit(f, route, oldBody, "	//go:norace\n"))
	f.Add("--- \"a/\\056\\056/x.go\"\n+++ \"b/\\056\\056/x.go\"\n@@ -1 +1 @@\n-x\n+y\n")
	f.Fuzz(func(t *testing.T, text string) {
		got := Checker{}.Check(verify.Patch{Diff: text, Finding: routeFinding}, base)
		if got.Allowed != (got.Reason == verify.ReasonAccepted) {
			t.Fatalf("inconsistent decision %+v", got)
		}
		if !got.Allowed {
			return
		}
		for name := range got.Changed {
			if path.Dir(name) != "internal/route" || path.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") {
				t.Fatalf("allowed a change of %s", name)
			}
		}
	})
}
