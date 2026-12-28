package propose

import (
	"errors"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/verify"
	"github.com/salmoriadev/brasa/internal/verify/scope"
	"github.com/salmoriadev/brasa/internal/verify/scope/diff"
)

const examples = "../../examples/"

func exampleRequest(rule finding.RuleID) Request {
	module := "github.com/salmoriadev/brasa/examples/"
	if rule == finding.RuleRegexHot {
		return Request{Source: os.DirFS(examples + "address-intake"), Finding: finding.Finding{
			Rule: rule, Service: "address-intake", Module: module + "address-intake",
			Function: module + "address-intake/address.Parse", File: "address/address.go", Line: 41,
			Stack: []string{"regexp.Compile", "regexp.MustCompile", module + "address-intake/address.Parse"},
		}}
	}
	return Request{Source: os.DirFS(examples + "invoice-export"), Finding: finding.Finding{
		Rule: rule, Service: "invoice-export", Module: module + "invoice-export",
		Function: module + "invoice-export/invoice.Render", File: "invoice/invoice.go", Line: 40,
		Stack: []string{"runtime.concatstrings", module + "invoice-export/invoice.Render"},
	}}
}

// oneFile is a module "example.com/m" with one file, main.go.
func oneFile(rule finding.RuleID, function, src string) Request {
	return Request{Source: fstest.MapFS{"main.go": {Data: []byte(src)}}, Finding: finding.Finding{
		Rule: rule, Service: "s", Module: "example.com/m", Function: "main." + function, File: "main.go",
	}}
}

const plainRegex = `package main

import "regexp"

// Valid reports whether s is a number.
func Valid(s string) bool {
	return regexp.MustCompile("^[0-9]+$").MatchString(s)
}
`

const plainConcat = `package main

// Repeat repeats s.
func Repeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}
`

// testProposer is what every Proposer must do.
func testProposer(t *testing.T, author verify.Author, p Proposer) {
	t.Run("examples", func(t *testing.T) {
		for _, rule := range []finding.RuleID{finding.RuleRegexHot, finding.RuleConcatLoop} {
			t.Run(string(rule), func(t *testing.T) {
				t.Parallel()
				checkProposal(t, author, p, exampleRequest(rule))
			})
		}
	})
	t.Run("small files", func(t *testing.T) {
		checkProposal(t, author, p, oneFile(finding.RuleRegexHot, "Valid", plainRegex))
		checkProposal(t, author, p, oneFile(finding.RuleConcatLoop, "Repeat", plainConcat))
	})
	t.Run("no newline at the end", func(t *testing.T) {
		checkProposal(t, author, p, oneFile(finding.RuleConcatLoop, "Repeat", strings.TrimSuffix(plainConcat, "\n")))
	})
	t.Run("trimpath file name", func(t *testing.T) {
		req := oneFile(finding.RuleConcatLoop, "Repeat", plainConcat)
		req.Finding.File = "example.com/m/main.go"
		checkProposal(t, author, p, req)
	})
	t.Run("unsupported", func(t *testing.T) {
		change := func(f func(*Request)) Request {
			req := oneFile(finding.RuleRegexHot, "Valid", plainRegex)
			f(&req)
			return req
		}
		for name, req := range map[string]Request{
			"rule":           change(func(r *Request) { r.Finding.Rule = finding.RuleGCPressure }),
			"unknown rule":   change(func(r *Request) { r.Finding.Rule = "other" }),
			"no function":    change(func(r *Request) { r.Finding.Function = "" }),
			"init":           change(func(r *Request) { r.Finding.Function = "main.init.0" }),
			"other function": change(func(r *Request) { r.Finding.Function = "main.Other" }),
			"other receiver": change(func(r *Request) { r.Finding.Function = "main.(*T).Valid" }),
			"no file":        change(func(r *Request) { r.Finding.File = "" }),
			"missing file":   change(func(r *Request) { r.Finding.File = "other.go" }),
			"outside file":   change(func(r *Request) { r.Finding.File = "../main.go" }),
			"absolute file":  change(func(r *Request) { r.Finding.File = "/go/pkg/mod/x@v1.0.0/main.go" }),
			"no source":      change(func(r *Request) { r.Source = nil }),
			"broken source":  oneFile(finding.RuleRegexHot, "Valid", plainRegex+"}"),
			"windows lines":  oneFile(finding.RuleRegexHot, "Valid", strings.ReplaceAll(plainRegex, "\n", "\r\n")),
		} {
			got, err := p.Propose(t.Context(), req)
			if !errors.Is(err, ErrUnsupported) {
				t.Errorf("%s: err = %v, want ErrUnsupported", name, err)
			}
			if !reflect.DeepEqual(got, Proposal{}) {
				t.Errorf("%s: a proposal came with the error: %+v", name, got)
			}
		}
	})
}

// checkProposal asks for a patch, applies it as the gate does, and checks that
// the result compiles. It returns the new content.
func checkProposal(t *testing.T, author verify.Author, p Proposer, req Request) string {
	t.Helper()
	got, err := p.Propose(t.Context(), req)
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if got.Patch.Author != author || !reflect.DeepEqual(got.Patch.Finding, req.Finding) {
		t.Errorf("author %q, finding %+v", got.Patch.Author, got.Patch.Finding)
	}
	if d := (scope.Checker{}).Check(got.Patch, req.Source); !d.Allowed {
		t.Fatalf("out of scope: %s: %s\n%s", d.Reason, d.Detail, got.Patch.Diff)
	}
	files, err := diff.Parse(got.Patch.Diff)
	if err != nil {
		t.Fatal(err)
	}
	src, err := diff.ReadOriginal(req.Source, files[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	after, _, err := files[0].Apply(src)
	if err != nil {
		t.Fatal(err)
	}
	compileFile(t, req.Source, files[0].Path, after)
	return string(after)
}

// std loads the standard library once for all the tests, because it is slow.
var std = func() *stdImporter {
	fset := token.NewFileSet()
	return &stdImporter{fset: fset, importer: importer.ForCompiler(fset, "source", nil)}
}()

type stdImporter struct {
	sync.Mutex
	fset     *token.FileSet
	importer types.Importer
}

// compileFile checks the types of a package with the new content of a file.
func compileFile(t *testing.T, source fs.FS, name string, content []byte) {
	t.Helper()
	std.Lock()
	defer std.Unlock()
	fset := std.fset
	var files []*ast.File
	names, err := fs.Glob(source, path.Join(path.Dir(name), "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		data := content
		if n != name {
			if strings.HasSuffix(n, "_test.go") {
				continue
			}
			if data, err = fs.ReadFile(source, n); err != nil {
				t.Fatal(err)
			}
		}
		f, err := parser.ParseFile(fset, n, data, 0)
		if err != nil {
			t.Fatalf("%v\n%s", err, data)
		}
		files = append(files, f)
	}
	conf := types.Config{Importer: std.importer}
	if _, err := conf.Check("p", fset, files, nil); err != nil {
		t.Fatalf("the new code does not compile: %v\n%s", err, content)
	}
}
