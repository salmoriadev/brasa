package sessions

import (
	"strconv"
	"sync"
	"testing"
)

func TestCount(t *testing.T) {
	r := &Registry{}
	if n := r.Count("country", "BR"); n != 0 {
		t.Errorf("empty registry: %d", n)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			country := "BR"
			if i%4 == 0 {
				country = "AR"
			}
			r.Add(Session{ID: strconv.Itoa(i), Attributes: map[string]string{"country": country}})
			r.Count("country", "BR")
		})
	}
	wg.Wait()
	r.Add(Session{ID: "1", Attributes: map[string]string{"country": "AR"}})
	if br, ar := r.Count("country", "BR"), r.Count("country", "AR"); br != 14 || ar != 6 {
		t.Errorf("BR %d and AR %d, want 14 and 6", br, ar)
	}
}

func BenchmarkCount(b *testing.B) {
	r := &Registry{}
	for i := range 500 {
		r.Add(Session{ID: strconv.Itoa(i), Attributes: map[string]string{"country": "BR", "device": "phone"}})
	}
	b.ReportAllocs()
	for b.Loop() {
		if r.Count("country", "BR") != 500 {
			b.Fatal("wrong count")
		}
	}
}
