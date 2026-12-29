package recipes

import "testing"

func TestScale(t *testing.T) {
	for _, test := range []struct {
		text   string
		factor float64
		want   string
	}{
		{"Mix 500 g of flour and 1/2 cup of milk.", 2, "Mix 1000 g of flour and 1 cup of milk."},
		{"Add 1.5 cups of milk, then 10ml of oil.", 0.5, "Add 0.75 cups of milk, then 5 ml of oil."},
		{"Bake for 35 minutes at 220 degrees.", 3, "Bake for 35 minutes at 220 degrees."},
		{"Use 1 kg.", 1.0 / 3, "Use 0.33 kg."},
		{"Use 3/0 g.", 1, "Use 3 g."},
		{"", 2, ""},
	} {
		if got := Scale(test.text, test.factor); got != test.want {
			t.Errorf("Scale(%q, %v) = %q, want %q", test.text, test.factor, got, test.want)
		}
	}
}

func BenchmarkScale(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if Scale("Mix 500 g of flour, 10 g of salt and 1/2 cup of milk.", 2) == "" {
			b.Fatal("empty recipe")
		}
	}
}
