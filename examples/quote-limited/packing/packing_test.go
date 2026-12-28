package packing

import (
	"errors"
	"reflect"
	"testing"
)

func TestSplit(t *testing.T) {
	options, err := Split([]int{3000, 4000, 2000})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Option{}
	for _, o := range options {
		got[o.Carrier] = o
	}
	want := map[string]Option{
		// 9 kg do not fit in one box, and both have 9 kg to pay for.
		"City Bikes": {"City Bikes", 2*450 + 9*210, [][]int{{0, 1}, {2}}},
		"Swift Mail": {"Swift Mail", 2*380 + 9*330, [][]int{{0, 2}, {1}}},
		"Green Van":  {"Green Van", 900 + 9*180, [][]int{{0, 1, 2}}},
	}
	if len(options) != len(Carriers) {
		t.Errorf("%d options", len(options))
	}
	for name, w := range want {
		g := got[name]
		if g.PriceCents != w.PriceCents || len(g.Boxes) != len(w.Boxes) {
			t.Errorf("got %+v, want %+v", g, w)
		}
	}
	if !reflect.DeepEqual(got["Green Van"], want["Green Van"]) {
		t.Errorf("got %+v", got["Green Van"])
	}
}

func TestSplitUsesEveryItemOnce(t *testing.T) {
	grams := []int{700, 4100, 2600, 900, 4900, 3300, 1200}
	options, err := Split(grams)
	if err != nil || len(options) != len(Carriers) {
		t.Fatalf("%d options, %v", len(options), err)
	}
	for i, o := range options {
		carrier, price, seen := Carriers[i], 0, make([]int, len(grams))
		for _, box := range o.Boxes {
			total := 0
			for _, item := range box {
				seen[item]++
				total += grams[item]
			}
			if total > carrier.MaxGrams {
				t.Errorf("%s: a box has %d grams", o.Carrier, total)
			}
			price += carrier.BoxCents + (total+999)/1000*carrier.CentsPerKilo
		}
		if price != o.PriceCents {
			t.Errorf("%s: the boxes cost %d, not %d", o.Carrier, price, o.PriceCents)
		}
		for item, times := range seen {
			if times != 1 {
				t.Errorf("%s: item %d is in %d boxes", o.Carrier, item, times)
			}
		}
	}
}

func TestSplitLeavesOutCarriers(t *testing.T) {
	options, err := Split([]int{28_000})
	if err != nil || len(options) != 2 || options[0].Carrier != "River Line" || options[1].Carrier != "Road Freight" {
		t.Errorf("options %+v, %v", options, err)
	}
	if options, err = Split([]int{70_000}); err != nil || options == nil || len(options) != 0 {
		t.Errorf("options %+v, %v", options, err)
	}
}

func TestSplitRefuses(t *testing.T) {
	for _, grams := range [][]int{nil, {0}, {-1}, {1_000_001}, make([]int, MaxItems+1)} {
		if _, err := Split(grams); !errors.Is(err, ErrInvalidOrder) {
			t.Errorf("%v: %v", grams, err)
		}
	}
}

func BenchmarkSplit(b *testing.B) {
	grams := make([]int, 10)
	for i := range grams {
		grams[i] = 500 + 370*i
	}
	for b.Loop() {
		if _, err := Split(grams); err != nil {
			b.Fatal(err)
		}
	}
}
