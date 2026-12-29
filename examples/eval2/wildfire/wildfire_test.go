package wildfire

import (
	"bytes"
	"testing"
)

func TestBurn(t *testing.T) {
	forest := Forest{3, []byte{
		Tree, Tree, Empty,
		Fire, Empty, Tree,
		Tree, Tree, Tree,
	}}
	original := bytes.Clone(forest.Places)
	for steps, want := range map[int][]byte{
		0: original,
		1: {Fire, Tree, Empty, Ash, Empty, Tree, Fire, Tree, Tree},
		2: {Ash, Fire, Empty, Ash, Empty, Tree, Ash, Fire, Tree},
		9: {Ash, Ash, Empty, Ash, Empty, Ash, Ash, Ash, Ash},
	} {
		if got := Burn(forest, steps).Places; !bytes.Equal(got, want) {
			t.Errorf("after %d steps: %v, want %v", steps, got, want)
		}
	}
	if !bytes.Equal(forest.Places, original) {
		t.Error("Burn changed the forest it received")
	}
	if got := forest.Count(Tree); got != 6 {
		t.Errorf("Count = %d trees, want 6", got)
	}
}

func BenchmarkBurn(b *testing.B) {
	forest := Forest{32, bytes.Repeat([]byte{Tree}, 32*32)}
	forest.Places[500] = Fire
	b.ReportAllocs()
	for b.Loop() {
		if Burn(forest, 20).Count(Ash) == 0 {
			b.Fatal("nothing burned")
		}
	}
}
