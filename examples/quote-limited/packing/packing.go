// Package packing splits an order into boxes at the lowest price.
package packing

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"sync"
)

// MaxItems bounds an order. The work is about three times larger for each item.
const MaxItems = 14

// ErrInvalidOrder is returned for an order that cannot be packed.
var ErrInvalidOrder = errors.New("invalid order")

// Carrier has the prices of one company.
type Carrier struct {
	Name     string
	MaxGrams int
	// A box costs BoxCents, and CentsPerKilo for each kilogram started.
	BoxCents, CentsPerKilo int
}

// Carriers are the ones that Split asks.
var Carriers = []Carrier{
	{"City Bikes", 8_000, 450, 210},
	{"Coast Air", 12_000, 1_900, 390},
	{"Green Van", 20_000, 900, 180},
	{"Night Post", 10_000, 700, 260},
	{"Parcel One", 25_000, 1_100, 170},
	{"River Line", 30_000, 1_500, 140},
	{"Road Freight", 60_000, 3_200, 90},
	{"Swift Mail", 5_000, 380, 330},
}

// Option is the best split of one carrier.
type Option struct {
	Carrier    string `json:"carrier"`
	PriceCents int    `json:"price_cents"`
	// Boxes has the positions of the items of each box.
	Boxes [][]int `json:"boxes"`
}

// Split returns the cheapest split of every carrier that can take the items,
// given their weights in grams. The carriers are computed at the same time.
func Split(grams []int) ([]Option, error) {
	if len(grams) == 0 || len(grams) > MaxItems {
		return nil, fmt.Errorf("%w: it must have from 1 to %d items", ErrInvalidOrder, MaxItems)
	}
	for _, g := range grams {
		if g <= 0 || g > 1_000_000 {
			return nil, fmt.Errorf("%w: weight of %d grams", ErrInvalidOrder, g)
		}
	}
	found := make([]*Option, len(Carriers))
	var wg sync.WaitGroup
	for i, carrier := range Carriers {
		wg.Go(func() { found[i] = carrier.split(grams) })
	}
	wg.Wait()
	options := []Option{}
	for _, option := range found {
		if option != nil {
			options = append(options, *option)
		}
	}
	return options, nil
}

// split tries every way to divide the items. Each set of items is a bit mask,
// and its best price comes from the ones of its subsets. It returns nil when an
// item is too heavy.
func (c Carrier) split(grams []int) *Option {
	sets := 1 << len(grams)
	box := make([]int, sets) // price of the set in a single box, 0 if it does not fit
	for set := 1; set < sets; set++ {
		total := 0
		for rest := set; rest != 0; rest &= rest - 1 {
			total += grams[bits.TrailingZeros(uint(rest))]
		}
		if total <= c.MaxGrams {
			box[set] = c.BoxCents + (total+999)/1000*c.CentsPerKilo
		}
	}
	best := make([]int, sets)
	last := make([]int, sets) // the box that completes the best split
	for set := 1; set < sets; set++ {
		best[set] = math.MaxInt
		// One box has the first item. Fixing it avoids trying the same split in
		// another order.
		first := set & -set
		others := set ^ first
		for part := others; ; part = (part - 1) & others {
			one := part | first
			if rest := best[set^one]; box[one] != 0 && rest != math.MaxInt && rest+box[one] < best[set] {
				best[set], last[set] = rest+box[one], one
			}
			if part == 0 {
				break
			}
		}
	}
	if best[sets-1] == math.MaxInt {
		return nil
	}
	option := &Option{Carrier: c.Name, PriceCents: best[sets-1]}
	for set := sets - 1; set != 0; set ^= last[set] {
		var items []int
		for rest := last[set]; rest != 0; rest &= rest - 1 {
			items = append(items, bits.TrailingZeros(uint(rest)))
		}
		option.Boxes = append(option.Boxes, items)
	}
	return option
}
