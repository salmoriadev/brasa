// Package shipping prices parcels for every carrier that can take them.
package shipping

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Errors returned by Quote.
var (
	ErrPostalCode = errors.New("invalid postal code")
	ErrItems      = errors.New("items need a positive quantity, weight and size")
	ErrNoCarrier  = errors.New("no carrier takes this parcel")
)

// Item is a product to ship. Sizes are per unit.
type Item struct {
	SKU      string `json:"sku"`
	Quantity int    `json:"quantity"`
	Grams    int    `json:"grams"`
	LengthCM int    `json:"length_cm"`
	WidthCM  int    `json:"width_cm"`
	HeightCM int    `json:"height_cm"`
}

// Option is the price of one carrier.
type Option struct {
	Carrier    string `json:"carrier"`
	PriceCents int    `json:"price_cents"`
	Days       int    `json:"days"`
	// Contents lists the parcel, such as "2x MUG-1, 1x LAMP".
	Contents string `json:"contents"`
}

type carrier struct {
	name      string
	maxKilos  int
	baseCents int
	kiloCents int
	zoneCents int
	days      int
	// cubicCM is the volume charged as one kilogram.
	cubicCM int
}

var (
	postalCode = regexp.MustCompile(`^(\d)\d{4}-?\d{3}$`)
	carriers   = []carrier{
		{"Economy Post", 30, 1290, 210, 180, 7, 6000},
		{"Express Post", 30, 2490, 390, 310, 2, 6000},
		{"Road Freight", 500, 4900, 95, 120, 9, 3000},
		{"City Courier", 10, 990, 450, 900, 1, 5000},
	}
	// zones is the distance from the warehouse for each first digit.
	zones = [10]int{1, 1, 2, 2, 3, 4, 5, 3, 0, 0}
)

// Quote prices items for every carrier able to deliver to destination, cheapest
// first. The charged weight is the larger of the real and the volumetric one,
// rounded up to a kilogram.
func Quote(destination string, items []Item) ([]Option, error) {
	match := postalCode.FindStringSubmatch(destination)
	if match == nil {
		return nil, ErrPostalCode
	}
	if len(items) == 0 {
		return nil, ErrItems
	}
	zone := zones[match[1][0]-'0']

	var grams, volume int
	var contents strings.Builder
	for i, item := range items {
		if min(item.Quantity, item.Grams, item.LengthCM, item.WidthCM, item.HeightCM) <= 0 {
			return nil, ErrItems
		}
		grams += item.Quantity * item.Grams
		volume += item.Quantity * item.LengthCM * item.WidthCM * item.HeightCM
		if i > 0 {
			contents.WriteString(", ")
		}
		contents.WriteString(strconv.Itoa(item.Quantity))
		contents.WriteString("x ")
		contents.WriteString(item.SKU)
	}

	options := make([]Option, 0, len(carriers))
	for _, c := range carriers {
		kilos := max(ceil(grams, 1000), ceil(volume, c.cubicCM))
		if kilos > c.maxKilos {
			continue
		}
		options = append(options, Option{
			Carrier:    c.name,
			PriceCents: c.baseCents + kilos*c.kiloCents + zone*c.zoneCents,
			Days:       c.days + zone,
			Contents:   contents.String(),
		})
	}
	if len(options) == 0 {
		return nil, ErrNoCarrier
	}
	slices.SortFunc(options, func(a, b Option) int {
		return cmp.Compare(a.PriceCents, b.PriceCents)
	})
	return options, nil
}

// ceil divides rounding up.
func ceil(value, unit int) int {
	return (value + unit - 1) / unit
}
