package logsearch

import "testing"

func TestSearch(t *testing.T) {
	lines := []string{"GET /a status=200", "GET /b status=503", "GET /c status=500"}
	for expression, want := range map[string]Result{
		`status=5\d\d`: {2, "GET /b status=503"},
		`^GET /c`:      {1, "GET /c status=500"},
		`POST`:         {},
		``:             {3, "GET /a status=200"},
	} {
		if got, err := Search(lines, expression); err != nil || got != want {
			t.Errorf("Search(%q) = %v, %v, want %v", expression, got, err, want)
		}
	}
	if _, err := Search(lines, "("); err == nil {
		t.Error("an invalid expression was accepted")
	}
}

func BenchmarkSearch(b *testing.B) {
	lines := make([]string, 500)
	for i := range lines {
		lines[i] = "10:00:00 GET /home status=200 ms=12"
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Search(lines, `status=5\d\d`); err != nil {
			b.Fatal(err)
		}
	}
}
