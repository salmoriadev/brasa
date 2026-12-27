// Package invoice writes invoices in the format accounting tools import.
package invoice

import (
	"strconv"
	"strings"
)

// Line is one product of an invoice. A negative quantity is a return.
type Line struct {
	SKU         string
	Description string
	Quantity    int
	UnitCents   int64
}

// Invoice is a numbered list of lines.
type Invoice struct {
	Number string
	Lines  []Line
}

// Render writes inv as semicolon-separated text: a header, one row per line in
// the original order, and the total. Lines with quantity zero were cancelled
// and are left out.
func Render(inv Invoice) string {
	out := "sku;description;quantity;unit;amount\n"
	var total int64
	for _, line := range inv.Lines {
		if line.Quantity == 0 {
			continue
		}
		amount := int64(line.Quantity) * line.UnitCents
		total += amount
		cells := []string{line.SKU, line.Description, strconv.Itoa(line.Quantity), money(line.UnitCents), money(amount)}
		for i, cell := range cells {
			if i > 0 {
				out += ";"
			}
			out += field(cell)
		}
		out += "\n"
	}
	return out + "total;;;;" + money(total) + "\n"
}

// field quotes text that would otherwise be read as more than one cell.
func field(text string) string {
	if !strings.ContainsAny(text, ";\"\r\n") {
		return text
	}
	return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
}

// money formats cents with two decimal places.
func money(cents int64) string {
	digits := make([]byte, 0, 24)
	if cents < 0 {
		digits = append(digits, '-')
		cents = -cents
	}
	digits = strconv.AppendInt(digits, cents/100, 10)
	digits = append(digits, '.', byte('0'+cents/10%10), byte('0'+cents%10))
	return string(digits)
}
