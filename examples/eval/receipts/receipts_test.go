package receipts

import "testing"

func TestPrint(t *testing.T) {
	got := Print([]Item{{"Mug", 2, 150}, {"A very long name", 1, 5}}, 16)
	want := "2x Mug......3.00\n1x A very long name.0.05\nTOTAL.......3.05\n"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := Print(nil, 10); got != "TOTAL.0.00\n" {
		t.Errorf("empty purchase %q", got)
	}
}

func BenchmarkPrint(b *testing.B) {
	items := make([]Item, 200)
	for i := range items {
		items[i] = Item{Name: "Product", Quantity: 2, Cents: i}
	}
	b.ReportAllocs()
	for b.Loop() {
		if Print(items, 48) == "" {
			b.Fatal("empty")
		}
	}
}
