package search

import (
	"slices"
	"sync"
	"testing"
)

func TestFind(t *testing.T) {
	x := NewIndex([]string{"Refund of a payment", "Delivery", "payment"})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for question, want := range map[string][]int{"PAYMENT refund": {0, 2}, "delivery": {1}, "none": nil, "": nil} {
				if got := x.Find(question, 5, nil); !slices.Equal(got, want) {
					t.Errorf("Find(%q) = %v, want %v", question, got, want)
				}
			}
			if got := x.Find("payment", 1, []int{9}); !slices.Equal(got, []int{9, 0}) {
				t.Errorf("limit of 1: %v", got)
			}
		})
	}
	wg.Wait()
}

func BenchmarkFind(b *testing.B) {
	x := NewIndex(slices.Repeat([]string{"Article about delivery and refund with details"}, 300))
	var space [5]int
	b.ReportAllocs()
	for b.Loop() {
		if len(x.Find("refund payment", 5, space[:0])) != 5 {
			b.Fatal("missing documents")
		}
	}
}
