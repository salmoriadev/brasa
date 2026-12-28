package routing

import "testing"

var routes = []Route{{`/users/\d+`, "accounts"}, {`(`, "broken"}, {`/a|/b`, "letters"}, {`/users/.*`, "rest"}}

func TestBackend(t *testing.T) {
	for path, want := range map[string]string{
		"/users/12": "accounts", "/users/x": "rest", "/users/12/": "rest", "/b": "letters", "/bc": "", "": "",
	} {
		got, ok := Backend(routes, path)
		if got != want || ok != (want != "") {
			t.Errorf("Backend(%q) = %q, %v, want %q", path, got, ok, want)
		}
	}
}

func BenchmarkBackend(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if got, _ := Backend(routes, "/users/x"); got != "rest" {
			b.Fatal(got)
		}
	}
}
