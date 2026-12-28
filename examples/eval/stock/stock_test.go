package stock

import (
	"strconv"
	"testing"
)

func TestLow(t *testing.T) {
	items := []Item{{"A", "north", 1, 5, "X"}, {"B", "south", 1, 5, "X"}, {"C", "north", 5, 5, "Y"}}
	for warehouse, want := range map[string]string{
		"north": `[{"missing":4,"quantity":1,"sku":"A","supplier":{"name":"X"},"warehouse":"north"}]`,
		"none":  `[]`,
	} {
		got, err := Low(items, warehouse)
		if err != nil || string(got) != want {
			t.Errorf("Low(%q) = %s, %v, want %s", warehouse, got, err, want)
		}
	}
}

func BenchmarkLow(b *testing.B) {
	var items []Item
	for i := range 500 {
		items = append(items, Item{SKU: strconv.Itoa(i), Warehouse: "w" + strconv.Itoa(i%4), Quantity: i % 100, Minimum: 10})
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Low(items, "w1"); err != nil {
			b.Fatal(err)
		}
	}
}
