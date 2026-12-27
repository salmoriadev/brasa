package shipping

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestQuote(t *testing.T) {
	mug := Item{SKU: "MUG-1", Quantity: 1, Grams: 400, LengthCM: 10, WidthCM: 10, HeightCM: 10}
	mugs := mug
	mugs.Quantity = 2
	pillow := Item{SKU: "PILLOW", Quantity: 1, Grams: 500, LengthCM: 50, WidthCM: 40, HeightCM: 20}
	kilo := Item{SKU: "KILO", Quantity: 1, Grams: 1000, LengthCM: 1, WidthCM: 1, HeightCM: 1}
	anvil := Item{SKU: "ANVIL", Quantity: 1, Grams: 40_000, LengthCM: 40, WidthCM: 20, HeightCM: 20}

	tests := []struct {
		name        string
		destination string
		items       []Item
		want        []Option
	}{
		{"nearest zone", "88010-120", []Item{mug}, []Option{
			{"City Courier", 1440, 1, "1x MUG-1"},
			{"Economy Post", 1500, 7, "1x MUG-1"},
			{"Express Post", 2880, 2, "1x MUG-1"},
			{"Road Freight", 4995, 9, "1x MUG-1"},
		}},
		{"farthest zone changes the order", "69005070", []Item{mug}, []Option{
			{"Economy Post", 2400, 12, "1x MUG-1"},
			{"Express Post", 4430, 7, "1x MUG-1"},
			{"Road Freight", 5595, 14, "1x MUG-1"},
			{"City Courier", 5940, 6, "1x MUG-1"},
		}},
		{"volume above weight", "88010-120", []Item{pillow, mugs}, []Option{
			{"Economy Post", 2760, 7, "1x PILLOW, 2x MUG-1"},
			{"City Courier", 5040, 1, "1x PILLOW, 2x MUG-1"},
			{"Express Post", 5220, 2, "1x PILLOW, 2x MUG-1"},
			{"Road Freight", 6230, 9, "1x PILLOW, 2x MUG-1"},
		}},
		{"exact kilogram is not rounded up", "88010-120", []Item{kilo}, []Option{
			{"City Courier", 1440, 1, "1x KILO"},
			{"Economy Post", 1500, 7, "1x KILO"},
			{"Express Post", 2880, 2, "1x KILO"},
			{"Road Freight", 4995, 9, "1x KILO"},
		}},
		{"exact capacity of the courier", "88010-120", []Item{{SKU: "BOX", Quantity: 10, Grams: 1000, LengthCM: 1, WidthCM: 1, HeightCM: 1}}, []Option{
			{"Economy Post", 3390, 7, "10x BOX"},
			{"City Courier", 5490, 1, "10x BOX"},
			{"Road Freight", 5850, 9, "10x BOX"},
			{"Express Post", 6390, 2, "10x BOX"},
		}},
		{"too heavy for most carriers", "01310-200", []Item{anvil}, []Option{
			{"Road Freight", 8820, 10, "1x ANVIL"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Quote(tt.destination, tt.items)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Quote = %+v\nwant    %+v", got, tt.want)
			}
		})
	}
}

func TestQuoteErrors(t *testing.T) {
	valid := Item{SKU: "A", Quantity: 1, Grams: 1, LengthCM: 1, WidthCM: 1, HeightCM: 1}
	with := func(change func(*Item)) []Item {
		item := valid
		change(&item)
		return []Item{valid, item}
	}
	tests := []struct {
		name        string
		destination string
		items       []Item
		want        error
	}{
		{"empty postal code", "", []Item{valid}, ErrPostalCode},
		{"short postal code", "8801-120", []Item{valid}, ErrPostalCode},
		{"text around postal code", "CEP 88010-120", []Item{valid}, ErrPostalCode},
		{"line break after postal code", "88010-120\n", []Item{valid}, ErrPostalCode},
		{"no items", "88010-120", nil, ErrItems},
		{"zero quantity", "88010-120", with(func(i *Item) { i.Quantity = 0 }), ErrItems},
		{"zero weight", "88010-120", with(func(i *Item) { i.Grams = 0 }), ErrItems},
		{"zero length", "88010-120", with(func(i *Item) { i.LengthCM = 0 }), ErrItems},
		{"zero width", "88010-120", with(func(i *Item) { i.WidthCM = 0 }), ErrItems},
		{"negative height", "88010-120", with(func(i *Item) { i.HeightCM = -1 }), ErrItems},
		{"too heavy", "88010-120", with(func(i *Item) { i.Grams = 500_000 }), ErrNoCarrier},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Quote(tt.destination, tt.items)
			if !errors.Is(err, tt.want) || got != nil {
				t.Errorf("Quote = %v, %v, want nil, %v", got, err, tt.want)
			}
		})
	}
}

func TestQuoteZones(t *testing.T) {
	item := []Item{{SKU: "A", Quantity: 1, Grams: 1, LengthCM: 1, WidthCM: 1, HeightCM: 1}}
	for digit, zone := range []int{1, 1, 2, 2, 3, 4, 5, 3, 0, 0} {
		options, err := Quote(fmt.Sprintf("%d0000-000", digit), item)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(options, func(o Option) bool { return o.Carrier == "Economy Post" })
		if got, want := options[i].PriceCents, 1500+180*zone; got != want || options[i].Days != 7+zone {
			t.Errorf("first digit %d: %+v, want %d cents and %d days", digit, options[i], want, 7+zone)
		}
	}
}

func BenchmarkQuote(b *testing.B) {
	items := make([]Item, 12)
	for i := range items {
		items[i] = Item{SKU: fmt.Sprintf("SKU-%05d", i*37), Quantity: 1 + i%3, Grams: 150 + 40*i, LengthCM: 10 + i, WidthCM: 12, HeightCM: 5}
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Quote("69005-070", items); err != nil {
			b.Fatal(err)
		}
	}
}
