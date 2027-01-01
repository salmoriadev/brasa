package bench

import (
	"testing"
)

func TestFindFunction(t *testing.T) {
	src := source{functions: map[string][]extent{}}
	if err := src.add("a.go", []byte(`package yaml

type T struct{}
type G[K comparable, V any] struct{}

func Func()              {}
func (T) Value()         {}
func (t *T) Pointer()    {}
func (g *G[K, V]) Get()  {}
func Generic[X any](x X) {}
func External()
`)); err != nil {
		t.Fatal(err)
	}
	const path = "gopkg.in/yaml.v3"
	tests := map[string]bool{
		"gopkg.in/yaml.v3.Func":                 true,
		"gopkg.in/yaml%2ev3.Func":               true,
		"gopkg.in/yaml.v3.T.Value":              true,
		"gopkg.in/yaml.v3.(*T).Value":           true,
		"gopkg.in/yaml.v3.(*T).Pointer":         true,
		"gopkg.in/yaml.v3.(*G).Get":             true,
		"gopkg.in/yaml.v3.Generic":              true,
		"gopkg.in/yaml.v3.Func.func1":           true,
		"gopkg.in/yaml.v3.(*T).Pointer.func2.1": true,
		"gopkg.in/yaml.v3.Missing.func1":        false,
		"gopkg.in/yaml.v3.External":             false, // no body in Go
		"gopkg.in/yaml.v3.Missing":              false,
		"gopkg.in/yaml.v3.Pointer":              false,
		"main.Func":                             false,
		"other/yaml.v3.Func":                    false,
	}
	for name, want := range tests {
		if got := src.find(name, path) != nil; got != want {
			t.Errorf("find(%s) = %v, want %v", name, got, want)
		}
	}
	src.name = "main"
	if src.find("main.Func", path) == nil {
		t.Error("a function of a main package is reported as main.Func in profiles")
	}
}

func TestParseProfileRejectsBadInput(t *testing.T) {
	const good = "PASS\nmode: atomic\nm/p/a.go:1.2,3.4 1 5\n"
	profile, err := parseProfile([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if got := profile[block{"m/p/a.go", position{1, 2}, position{3, 4}}]; got != 5 {
		t.Errorf("count = %d, want 5", got)
	}
	for name, text := range map[string]string{
		"no profile":   "PASS\n",
		"no blocks":    "PASS\nmode: atomic\n",
		"extra output": good + "bye\n",
		"cut":          good + "m/p/a.go:5.2,6.",
		"overflow":     "PASS\nmode: atomic\nm/p/a.go:1.2,3.4 1 99999999999999999999\n",
	} {
		if _, err := parseProfile([]byte(text)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestExactPattern(t *testing.T) {
	if got, want := exactly("BenchmarkA/n=1.5/[x]"), `^BenchmarkA$/^n=1\.5$/^\[x\]$`; got != want {
		t.Errorf("exactly = %s, want %s", got, want)
	}
}
