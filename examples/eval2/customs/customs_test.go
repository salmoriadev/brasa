package customs

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

var valid = Declaration{
	"sender": "Ana", "receiver": "Bruno", "tax_id": "BR12345678", "goods_code": "8471.30", "origin": "BR", "value": "USD 10.00",
}

func TestProblems(t *testing.T) {
	if got := Problems(valid); len(got) != 0 {
		t.Errorf("a valid declaration has problems: %q", got)
	}
	for _, test := range []struct{ field, value, want string }{
		{"sender", "", "sender is missing"},
		{"receiver", strings.Repeat("é", 41), "receiver is longer than 40"},
		{"tax_id", "br12345678", "tax_id has an unknown format"},
		{"goods_code", "8471.3", "goods_code has an unknown format"},
		{"origin", "BRA", "origin has an unknown format"},
		{"value", "USD 10", "value has an unknown format"},
		{"notes", strings.Repeat("x", 201), "notes is longer than 200"},
	} {
		d := maps.Clone(valid)
		d[test.field] = test.value
		if got := Problems(d); !slices.Equal(got, []string{test.want}) {
			t.Errorf("%s = %q: got %q, want %q", test.field, test.value, got, test.want)
		}
	}
	if got := Problems(nil); len(got) != 6 {
		t.Errorf("an empty declaration has %d problems, want 6: %q", len(got), got)
	}
}

func BenchmarkProblems(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if len(Problems(valid)) != 0 {
			b.Fatal("unexpected problem")
		}
	}
}
