package orgchart

import "testing"

func TestOutline(t *testing.T) {
	company := &Person{"Ana", "president", []*Person{
		{"Bruno", "director", []*Person{{"Carla", "analyst", nil}}},
		{"Davi", "director", nil},
	}}
	want := "Ana, president\n  Bruno, director\n    Carla, analyst\n  Davi, director\n"
	if got := company.Outline(0); got != want {
		t.Errorf("Outline = %q, want %q", got, want)
	}
	if got := company.find("Bruno").Outline(0); got != "Bruno, director\n  Carla, analyst\n" {
		t.Errorf("Outline of Bruno = %q", got)
	}
	if got := company.find("Zeca"); got != nil {
		t.Errorf("found %v", got)
	}
}

func BenchmarkOutline(b *testing.B) {
	company := hire("P1", 10, "president", "director", "analyst")
	b.ReportAllocs()
	for b.Loop() {
		if company.Outline(0) == "" {
			b.Fatal("empty outline")
		}
	}
}
