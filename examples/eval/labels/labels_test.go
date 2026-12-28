package labels

import "testing"

func TestSheet(t *testing.T) {
	labels := []Label{{"A", 5}, {"B", 1234}, {"C", 100}}
	for columns, want := range map[int]string{
		0: "A 0.05\nB 12.34\nC 1.00",
		2: "A 0.05 | B 12.34\nC 1.00",
		9: "A 0.05 | B 12.34 | C 1.00",
	} {
		if got := Sheet(labels, columns); got != want {
			t.Errorf("%d columns: %q, want %q", columns, got, want)
		}
	}
	if got := Sheet(nil, 3); got != "" {
		t.Errorf("no labels: %q", got)
	}
}

func BenchmarkSheet(b *testing.B) {
	labels := make([]Label, 300)
	for i := range labels {
		labels[i] = Label{SKU: "SKU-00001", Cents: i}
	}
	b.ReportAllocs()
	for b.Loop() {
		if Sheet(labels, 3) == "" {
			b.Fatal("empty")
		}
	}
}
