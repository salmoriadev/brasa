package invoice

import (
	"encoding/csv"
	"fmt"
	"slices"
	"strings"
	"testing"
)

const header = "sku;description;quantity;unit;amount\n"

func TestRender(t *testing.T) {
	tests := []struct {
		name  string
		lines []Line
		want  string
	}{
		{"no lines", nil, header + "total;;;;0.00\n"},
		{
			"one line", []Line{{"MUG-1", "Blue mug", 3, 1999}},
			header + "MUG-1;Blue mug;3;19.99;59.97\ntotal;;;;59.97\n",
		},
		{
			"original order and repeated products",
			[]Line{{"B", "Second", 1, 200}, {"A", "First", 2, 150}, {"B", "Second", 1, 200}},
			header + "B;Second;1;2.00;2.00\nA;First;2;1.50;3.00\nB;Second;1;2.00;2.00\ntotal;;;;7.00\n",
		},
		{
			"return larger than the sale", []Line{{"A", "Sale", 1, 5}, {"A", "Return", -3, 5}},
			header + "A;Sale;1;0.05;0.05\nA;Return;-3;0.05;-0.15\ntotal;;;;-0.10\n",
		},
		{
			"discount and free item", []Line{{"D", "Coupon", 1, -1050}, {"F", "Gift", 1, 0}},
			header + "D;Coupon;1;-10.50;-10.50\nF;Gift;1;0.00;0.00\ntotal;;;;-10.50\n",
		},
		{
			"separators and quotes", []Line{{"A;1", `Screen 24" wide`, 1, 100}},
			header + "\"A;1\";\"Screen 24\"\" wide\";1;1.00;1.00\ntotal;;;;1.00\n",
		},
		{
			"line breaks", []Line{{"A", "two\nlines", 1, 100}, {"B", "old\rmac", 1, 100}},
			header + "A;\"two\nlines\";1;1.00;1.00\nB;\"old\rmac\";1;1.00;1.00\ntotal;;;;2.00\n",
		},
		{
			"empty and accented text", []Line{{"", "", 1, 100}, {"C", "Pão de açúcar", 1, 100}},
			header + ";;1;1.00;1.00\nC;Pão de açúcar;1;1.00;1.00\ntotal;;;;2.00\n",
		},
		{
			"amount beyond 32 bits", []Line{{"A", "Machine", 1000, 9_999_999_99}},
			header + "A;Machine;1000;9999999.99;9999999990.00\ntotal;;;;9999999990.00\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := slices.Clone(tt.lines)
			if got := Render(Invoice{Number: "1", Lines: tt.lines}); got != tt.want {
				t.Errorf("Render = %q\nwant     %q", got, tt.want)
			}
			if !slices.Equal(tt.lines, before) {
				t.Error("Render changed its input")
			}
		})
	}
}

func TestRenderLongInvoiceIsReadable(t *testing.T) {
	inv := longInvoice(400)
	reader := csv.NewReader(strings.NewReader(Render(inv)))
	reader.Comma = ';'
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if want := len(inv.Lines) + 2; len(rows) != want {
		t.Fatalf("got %d rows, want %d", len(rows), want)
	}
	for i, line := range inv.Lines {
		if row := rows[i+1]; row[0] != line.SKU || row[1] != line.Description {
			t.Fatalf("row %d = %q, want %q %q", i+1, row, line.SKU, line.Description)
		}
	}
}

func longInvoice(lines int) Invoice {
	products := []string{"Cotton shirt, white", "Desk lamp; 40 W", `Monitor 27" with stand`, "Notebook, 200 pages", "Café torrado 500 g"}
	inv := Invoice{Number: "2026-0001"}
	for i := range lines {
		inv.Lines = append(inv.Lines, Line{
			SKU:         fmt.Sprintf("SKU-%05d", i*37),
			Description: products[i%len(products)],
			Quantity:    1 + i%9,
			UnitCents:   int64(499 + i*113%20000),
		})
	}
	return inv
}

func BenchmarkRender(b *testing.B) {
	inv := longInvoice(400)
	b.ReportAllocs()
	for b.Loop() {
		Render(inv)
	}
}
