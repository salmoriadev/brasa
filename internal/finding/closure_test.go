package finding

import "testing"

func TestEnclosing(t *testing.T) {
	for function, want := range map[string]string{
		"example.com/a/b.F":              "example.com/a/b.F",
		"example.com/a/b.F.func1":        "example.com/a/b.F",
		"example.com/a/b.F.1":            "example.com/a/b.F",
		"example.com/a/b.F.func2.1":      "example.com/a/b.F",
		"example.com/a/b.F-range1":       "example.com/a/b.F",
		"example.com/a/b.F.func1-range2": "example.com/a/b.F",
		"example.com/a/b.(*T).M.func1":   "example.com/a/b.(*T).M",
		"example.com/a/b.T.M.gowrap1":    "example.com/a/b.T.M",
		"example.com/a/b.func1":          "example.com/a/b.func1",
		"example.com/a/b.Parse2":         "example.com/a/b.Parse2",
		"example.com/a/b.T.func1x":       "example.com/a/b.T.func1x",
		"main.main.func1":                "main.main",
		"main.func1":                     "main.func1",
		"":                               "",
		"gopkg.in/yaml%2ev3.unmarshal.1": "gopkg.in/yaml%2ev3.unmarshal",
	} {
		if got := Enclosing(function); got != want {
			t.Errorf("Enclosing(%q) = %q, want %q", function, got, want)
		}
	}
}
