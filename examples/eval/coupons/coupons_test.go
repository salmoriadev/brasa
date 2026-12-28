package coupons

import "testing"

func TestDiscount(t *testing.T) {
	c := NewChecker([]Campaign{{"A.B", 2, 10}, {"VIP", 3, 25}, {"VIP", 3, 30}})
	for code, want := range map[string]int{
		"A.B-SC12": 10, "AxB-SC12": 0, "A.B-SC123": 0, "A.B-sc12": 0,
		"VIP-SP001": 25, "VIP-SP001 ": 0, "VIP-S1001": 0, "": 0,
	} {
		if got := c.Discount(code); got != want {
			t.Errorf("Discount(%q) = %d, want %d", code, got, want)
		}
	}
}

func BenchmarkDiscount(b *testing.B) {
	c := NewChecker([]Campaign{{"WELCOME", 4, 10}, {"SUMMER", 6, 15}, {"VIP", 8, 25}})
	b.ReportAllocs()
	for b.Loop() {
		if c.Discount("VIP-SP00012345") != 25 {
			b.Fatal("wrong discount")
		}
	}
}
