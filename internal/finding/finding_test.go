package finding

import (
	"slices"
	"testing"

	"github.com/salmoriadev/brasa/internal/profile"
)

func frames(names ...string) []profile.Frame {
	var out []profile.Frame
	for _, name := range names {
		out = append(out, profile.ParseName(name))
	}
	return out
}

func base() Finding {
	return Finding{
		Rule: RuleRegexHot, Service: "checkout", Module: "example.com/checkout",
		Function: "main.handler", Stack: []string{"regexp.MustCompile", "main.handler"},
	}
}

func TestFingerprintIgnoresWhatChangesBetweenDeploys(t *testing.T) {
	a, b := base(), base()
	b.Service, b.File, b.Line, b.Share, b.Samples, b.Resource = "other", "x.go", 99, 0.5, 7, ResourceCPU
	if Fingerprint(a) != Fingerprint(b) {
		t.Error("fingerprint depends on service, file, line, share, samples or resource")
	}
}

func TestFingerprintIgnoresAddressesAndClosureNumbers(t *testing.T) {
	of := func(names ...string) string {
		f := base()
		f.Stack = Excerpt(frames(names...))
		f.Function = f.Stack[len(f.Stack)-1]
		return Fingerprint(f)
	}
	a := of("regexp.MustCompile", "main.handler.func1")
	b := of("regexp.MustCompile+0x1c", "main.handler.func7.2")
	if a != b {
		t.Error("fingerprint depends on addresses or closure numbers")
	}
}

func TestFingerprintDistinguishes(t *testing.T) {
	seen := map[string]string{Fingerprint(base()): "base"}
	for name, change := range map[string]func(*Finding){
		"rule":     func(f *Finding) { f.Rule = RuleConcatLoop },
		"module":   func(f *Finding) { f.Module = "example.com/cart" },
		"function": func(f *Finding) { f.Function = "main.other" },
		"stack":    func(f *Finding) { f.Stack = []string{"regexp.Compile", "main.handler"} },
		"joined":   func(f *Finding) { f.Stack = []string{"regexp.MustCompilemain.handler"} },
		"shifted":  func(f *Finding) { f.Function, f.Stack = "main.handlerr", []string{"egexp.MustCompile", "main.handler"} },
		"service":  func(f *Finding) { f.Module = "" },
		"service2": func(f *Finding) { f.Module, f.Service = "", "cart" },
		"tag":      func(f *Finding) { f.Module, f.Service = "", "example.com/checkout" },
	} {
		f := base()
		change(&f)
		fp := Fingerprint(f)
		if other, ok := seen[fp]; ok {
			t.Errorf("%s has the fingerprint of %s", name, other)
		}
		seen[fp] = name
	}
}

// TestFingerprintIsPinned fails when the encoding changes. Stored findings
// would no longer match: change fingerprintVersion together with this value.
func TestFingerprintIsPinned(t *testing.T) {
	const want = "02c2d12aff6f7f29f1ae5943b35619b2289cf671441eb86918c5c567173d2a96"
	if got := Fingerprint(base()); got != want {
		t.Errorf("fingerprint = %s, want %s", got, want)
	}
}

func TestAttribute(t *testing.T) {
	stack := frames("regexp.Compile", "sort.Slice", "shop/cart.Add", "main.main")
	if got := Attribute(stack, ""); got != 2 {
		t.Errorf("Attribute = %d, want 2", got)
	}
	if got := Attribute(frames("runtime.mallocgc", "runtime.main"), ""); got != -1 {
		t.Errorf("Attribute without user code = %d, want -1", got)
	}
}

func TestExcerptIgnoresRecursionDepth(t *testing.T) {
	once := Excerpt(frames("regexp.Compile", "text/template.(*state).walk", "main.render"))
	deep := Excerpt(frames("regexp.Compile", "text/template.(*state).walk", "text/template.(*state).walk", "main.render"))
	if !slices.Equal(once, deep) {
		t.Errorf("%v != %v", once, deep)
	}
}

func TestOwnerModule(t *testing.T) {
	const app = "example.com/app"
	tests := []struct{ name, function, file, service, want string }{
		{"main", "main.main", "/src/main.go", app, app},
		{"main, unknown", "main.main", "/src/main.go", "", ""},
		{"own package", "example.com/app/cart.Add", "/src/cart/cart.go", app, app},
		{"similar prefix", "example.com/apple.Add", "/src/a.go", app, ""},
		{"module cache", "github.com/x/y/z.F", "/go/pkg/mod/github.com/x/y@v1.2.0/z/f.go", app, "github.com/x/y"},
		{"trimpath", "github.com/x/y/z.F", "github.com/x/y@v1.2.0/z/f.go", app, "github.com/x/y"},
		{"module root", "github.com/x/y.F", "github.com/x/y@v1.2.0/f.go", "", "github.com/x/y"},
		{"major version", "github.com/x/y/v2/z.F", "/go/pkg/mod/github.com/x/y/v2@v2.0.0/z/f.go", app, "github.com/x/y/v2"},
		{"upper case", "github.com/BurntSushi/toml.Decode", "/go/pkg/mod/github.com/!burnt!sushi/toml@v1.4.0/d.go", app, "github.com/BurntSushi/toml"},
		{"escaped dot", "gopkg.in/yaml%2ev3.Load", "/go/pkg/mod/gopkg.in/yaml.v3@v3.0.1/y.go", app, "gopkg.in/yaml.v3"},
		{"nested module", "example.com/app/lib.F", "/go/pkg/mod/example.com/app/lib@v0.1.0/f.go", app, "example.com/app/lib"},
		{"installed main", "main.main", "/go/pkg/mod/example.com/tool@v1.0.0/main.go", "", "example.com/tool"},
		{"vendored", "github.com/x/y.F", "/src/vendor/github.com/x/y/f.go", app, ""},
		{"version of something else", "github.com/x/y.F", "/build@v2/f.go", app, ""},
		{"main under a directory with @v", "main.main", "/build@v2/main.go", app, app},
	}
	for _, tt := range tests {
		f := profile.ParseName(tt.function)
		f.File = tt.file
		if got := OwnerModule(f, tt.service); got != tt.want {
			t.Errorf("%s: OwnerModule = %q, want %q", tt.name, got, tt.want)
		}
	}
}
