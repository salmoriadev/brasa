package contacts

import (
	"errors"
	"testing"
)

func TestClosest(t *testing.T) {
	b := &Book{names: []string{"ana lima", "bruno lima", "ana gomes"}}
	for _, tt := range []struct {
		name, phone, want string
		differ            int
		err               error
	}{
		{"Ana Lima", "+55 48999990000", "ana lima", 0, nil},
		{"anna gomes", "+5548999990000", "ana gomes", 1, nil},
		{"brun lina", "+1 20255501", "", 0, ErrPhone},
		{"brun lina", "+12 20255501", "bruno lima", 2, nil},
		{"ana", "", "", 0, ErrPhone},
		{"ana", "55 48999990000", "", 0, ErrPhone},
	} {
		got, differ, err := b.Closest(tt.name, tt.phone)
		if got != tt.want || differ != tt.differ || !errors.Is(err, tt.err) {
			t.Errorf("Closest(%q, %q) = %q, %d, %v", tt.name, tt.phone, got, differ, err)
		}
	}
}

func BenchmarkClosest(b *testing.B) {
	book := &Book{}
	for i := range 120 {
		book.names = append(book.names, "contact number "+string(rune('a'+i%26)))
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := book.Closest("contact numbre z", "+55 48999990000"); err != nil {
			b.Fatal(err)
		}
	}
}
