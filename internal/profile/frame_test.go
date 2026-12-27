package profile

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	pprof "github.com/google/pprof/profile"
)

func TestParseName(t *testing.T) {
	tests := []struct{ raw, function, pkg, symbol, suffix string }{
		{"main.handler", "main.handler", "main", "handler", ""},
		{"main.handler+0x1f", "main.handler", "main", "handler", ""},
		{"main.handler.func1", "main.handler", "main", "handler", ".func1"},
		{"main.handler.func1.2", "main.handler", "main", "handler", ".func1.2"},
		{"main.handler.func12.3.4", "main.handler", "main", "handler", ".func12.3.4"},
		{"main.handler.gowrap1", "main.handler", "main", "handler", ".gowrap1"},
		{"main.handler.func2.deferwrap1", "main.handler", "main", "handler", ".func2.deferwrap1"},
		{"main.handler-range1", "main.handler", "main", "handler", "-range1"},
		{"main.handler.func1-range2", "main.handler", "main", "handler", ".func1-range2"},
		{"main.(*Server).Handle-fm", "main.(*Server).Handle", "main", "(*Server).Handle", "-fm"},
		{"main.(*Server).Handle.func1", "main.(*Server).Handle", "main", "(*Server).Handle", ".func1"},
		{"main.Server.Handle", "main.Server.Handle", "main", "Server.Handle", ""},
		{"main.(*T).func1", "main.(*T).func1", "main", "(*T).func1", ""},
		{"main.func1", "main.func1", "main", "func1", ""},
		{"main.function1", "main.function1", "main", "function1", ""},
		{"main.Map[...]", "main.Map", "main", "Map", ""},
		{"main.Map[go.shape.int,example.com/x/y.T[int]].func1", "main.Map", "main", "Map", ".func1"},
		{"main.(*Set[go.shape.int]).Add", "main.(*Set).Add", "main", "(*Set).Add", ""},
		{"main.outer.func1.inner.func2", "main.outer.inner", "main", "outer.inner", ".func1.func2"},
		{"main.init.0", "main.init.0", "main", "init.0", ""},
		{"main.init.0.func1", "main.init.0", "main", "init.0", ".func1"},
		{"main.init.func3", "main.init", "main", "init", ".func3"},
		{"main.glob..func1", "main.glob", "main", "glob", ".func1"},
		{"github.com/a/b.c/d.F", "github.com/a/b.c/d.F", "github.com/a/b.c/d", "F", ""},
		{"gopkg.in/yaml%2ev3.Unmarshal", "gopkg.in/yaml%2ev3.Unmarshal", "gopkg.in/yaml.v3", "Unmarshal", ""},
		{"gopkg.in/yaml%252ev3.Load.func1", "gopkg.in/yaml%2ev3.Load", "gopkg.in/yaml.v3", "Load", ".func1"},
		{"gopkg.in/yaml%2ev3.(*node).get", "gopkg.in/yaml%2ev3.(*node).get", "gopkg.in/yaml.v3", "(*node).get", ""},
		{"type:.eq.main.T", "type:.eq.main.T", "", "type:.eq.main.T", ""},
		{"memeqbody", "memeqbody", "", "memeqbody", ""},
		{"0x4a3b2c", Unknown, "", Unknown, ""},
		{"", Unknown, "", Unknown, ""},
	}
	for _, tt := range tests {
		want := Frame{Function: tt.function, Package: tt.pkg, Symbol: tt.symbol, Suffix: tt.suffix}
		if got := ParseName(tt.raw); got != want {
			t.Errorf("ParseName(%q) = %+v, want %+v", tt.raw, got, want)
		}
	}
}

func TestParseNameIsIdempotent(t *testing.T) {
	for _, raw := range []string{"main.f.func1.2", "gopkg.in/yaml%252ev3.Load.func1", "main.(*S[...]).M-fm", "main.glob..func1"} {
		once := ParseName(raw).Function
		if twice := ParseName(once).Function; twice != once {
			t.Errorf("%q: %q became %q", raw, once, twice)
		}
	}
}

func TestInitializer(t *testing.T) {
	for raw, want := range map[string]bool{
		"main.init":         true,
		"main.init.0":       true,
		"runtime.doInit1":   true,
		"a.com/b.init.1":    true,
		"main.init.func1":   false, // var handler = func() {...} runs later
		"main.init.0.func1": false,
		"main.T.init":       false,
		"main.initialize":   false,
	} {
		if got := ParseName(raw).Initializer(); got != want {
			t.Errorf("Initializer(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestStandard(t *testing.T) {
	tests := []struct {
		name, module string
		want         bool
	}{
		{"regexp.Compile", "", true},
		{"net/http.(*conn).serve", "", true},
		{"vendor/golang.org/x/net/http2/hpack.(*Decoder).Write", "", true},
		{"memeqbody", "", true},
		{"main.main", "", false},
		{"golang.org/x/net/http2.(*Framer).ReadFrame", "", false},
		{"shop/cart.Add", "", false},
		{"shop/cart.Add", "shop", false},
		{"log/store.Add", "", true},
		{"log/store.Add", "log/store", false},
	}
	for _, tt := range tests {
		if got := ParseName(tt.name).Standard(tt.module); got != tt.want {
			t.Errorf("Standard(%q, module %q) = %v, want %v", tt.name, tt.module, got, tt.want)
		}
	}
}

func TestStandardRootsMatchToolchain(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "std").Output()
	if err != nil {
		t.Skipf("go command unavailable: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if root, _, _ := strings.Cut(pkg, "/"); !standardRoots[root] {
			t.Errorf("standardRoots lacks %q", root)
		}
	}
}

func TestStackExpandsInlinedFrames(t *testing.T) {
	fn := func(name string) *pprof.Function { return &pprof.Function{Name: name, Filename: "main.go"} }
	stack := Stack(&pprof.Sample{Location: []*pprof.Location{
		{Line: []pprof.Line{{Function: fn("main.inner"), Line: 3}, {Function: fn("main.middle.func1"), Line: 5}}},
		{Address: 0x1234},
		{Line: []pprof.Line{{Function: fn("main.main"), Line: 9}}},
	}})
	var got []string
	for _, f := range stack {
		got = append(got, f.Function)
	}
	if want := []string{"main.inner", "main.middle", Unknown, "main.main"}; !slices.Equal(got, want) {
		t.Errorf("stack = %v, want %v", got, want)
	}
	if stack[0].Line != 3 || stack[1].Line != 5 || stack[0].File != "main.go" {
		t.Errorf("positions were lost: %+v", stack)
	}
}
