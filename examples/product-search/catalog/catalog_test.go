package catalog

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
)

func sample() []Product {
	return []Product{
		{ID: "p5", Name: "Desk", Category: "home", PriceCents: 9000, Stock: 1, Tags: []string{"wood"}, Attributes: []Attribute{{"color", "brown"}}},
		{ID: "p2", Name: "Lamp", Category: "home", PriceCents: 3000, Stock: 4, Tags: []string{"light", "sale"}, Attributes: []Attribute{{"color", "white"}}},
		{ID: "p4", Name: "Ball", Category: "sport", PriceCents: 3000, Stock: 9, Tags: []string{"sale"}},
		{ID: "p1", Name: "Rug", Category: "home", PriceCents: 3000, Stock: 2},
		{ID: "p3", Name: "Vase", Category: "home", PriceCents: 1000, Stock: 0, Tags: []string{"sale"}},
	}
}

func TestSearch(t *testing.T) {
	tests := []struct {
		name  string
		query Query
		want  []string
	}{
		{"everything in stock, by price and ID", Query{}, []string{"p1", "p2", "p4", "p5"}},
		{"category", Query{Category: "home"}, []string{"p1", "p2", "p5"}},
		{"any of several tags", Query{Tag: "sale"}, []string{"p2", "p4"}},
		{"price limit is inclusive", Query{MaxPriceCents: 3000}, []string{"p1", "p2", "p4"}},
		{"price just below", Query{MaxPriceCents: 2999}, []string{}},
		{"all filters", Query{Category: "home", Tag: "sale", MaxPriceCents: 5000}, []string{"p2"}},
		{"limit keeps the cheapest", Query{Limit: 2}, []string{"p1", "p2"}},
		{"limit one below the matches", Query{Limit: 3}, []string{"p1", "p2", "p4"}},
		{"limit equal to the matches", Query{Limit: 4}, []string{"p1", "p2", "p4", "p5"}},
		{"limit above the matches", Query{Limit: 10}, []string{"p1", "p2", "p4", "p5"}},
		{"unknown category", Query{Category: "food"}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := New(sample()).Search(tt.query)
			if got == nil {
				t.Fatal("Search = nil, want a non-nil slice")
			}
			ids := []string{}
			for _, product := range got {
				ids = append(ids, product.ID)
			}
			if !slices.Equal(ids, tt.want) {
				t.Errorf("Search = %v, want %v", ids, tt.want)
			}
		})
	}
}

func TestSearchReturnsWholeProducts(t *testing.T) {
	got := New(sample()).Search(Query{Tag: "light"})
	if want := sample()[1:2]; !reflect.DeepEqual(got, want) {
		t.Errorf("Search = %+v\nwant     %+v", got, want)
	}
}

func TestSearchResultBelongsToTheCaller(t *testing.T) {
	catalog := New(sample())
	for _, product := range catalog.Search(Query{}) {
		for i := range product.Tags {
			product.Tags[i] = "changed"
		}
		for i := range product.Attributes {
			product.Attributes[i].Value = "changed"
		}
	}
	first := catalog.Search(Query{Tag: "light"})
	if want := sample()[1:2]; !reflect.DeepEqual(first, want) {
		t.Errorf("after changing a result, Search = %+v\nwant %+v", first, want)
	}
	first[0].Name = "changed"
	if again := catalog.Search(Query{Tag: "light"}); again[0].Name != "Lamp" {
		t.Errorf("after renaming a result, Search returns %q", again[0].Name)
	}
}

func TestNewCopiesItsInput(t *testing.T) {
	products := sample()
	catalog := New(products)
	products[1].Tags[0] = "changed"
	products[1].Attributes[0].Value = "changed"
	products[1].Name = "changed"
	if got, want := catalog.Search(Query{Tag: "light"}), sample()[1:2]; !reflect.DeepEqual(got, want) {
		t.Errorf("Search = %+v\nwant     %+v", got, want)
	}
}

func TestSearchConcurrently(t *testing.T) {
	catalog := New(sample())
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 50 {
				got := catalog.Search(Query{Category: "home"})
				if len(got) != 3 || got[0].ID != "p1" {
					t.Errorf("Search returned %d products", len(got))
					return
				}
				got[1].Tags[0] = "changed"
				got[1].Attributes[0].Value = "changed"
			}
		})
	}
	wg.Wait()
}

func BenchmarkSearch(b *testing.B) {
	categories := []string{"home", "sport", "toys", "garden", "books", "music", "pets", "office"}
	products := make([]Product, 4000)
	for i := range products {
		products[i] = Product{
			ID: fmt.Sprintf("p%05d", i*7919%100000), Name: fmt.Sprintf("Product %d", i),
			Category: categories[i%len(categories)], PriceCents: int64(500 + i*7577%50000), Stock: i % 10,
			Tags:       []string{"new", fmt.Sprintf("brand-%d", i%40), fmt.Sprintf("season-%d", i%4)},
			Attributes: []Attribute{{"color", "blue"}, {"size", "M"}, {"origin", "BR"}, {"material", "cotton"}},
		}
	}
	catalog := New(products)
	query := Query{Category: "garden", MaxPriceCents: 20000, Limit: 20}
	b.ReportAllocs()
	for b.Loop() {
		if got := catalog.Search(query); len(got) != query.Limit {
			b.Fatalf("got %d products", len(got))
		}
	}
}
