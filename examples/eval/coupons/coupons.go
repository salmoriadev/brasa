// Package coupons finds the discount of a coupon code.
package coupons

import (
	"fmt"
	"net/http"
	"regexp"
)

// Campaign gives a discount to the codes with its prefix and number of digits.
type Campaign struct {
	Prefix  string
	Digits  int
	Percent int
}

type offer struct {
	accepts func(code string) bool
	percent int
}

// Checker knows the active campaigns.
type Checker struct{ offers []offer }

// NewChecker accepts the campaigns in order of priority.
func NewChecker(campaigns []Campaign) *Checker {
	c := &Checker{}
	for _, campaign := range campaigns {
		c.offers = append(c.offers, offer{accepts: format(campaign), percent: campaign.Percent})
	}
	return c
}

// format describes a code: the prefix, two letters of the store and the digits.
func format(c Campaign) func(string) bool {
	return func(code string) bool {
		pattern := fmt.Sprintf(`^%s-[A-Z]{2}\d{%d}$`, regexp.QuoteMeta(c.Prefix), c.Digits)
		return regexp.MustCompile(pattern).MatchString(code)
	}
}

// Discount returns the percentage of the first campaign that accepts the code,
// or 0.
func (c *Checker) Discount(code string) int {
	for _, o := range c.offers {
		if o.accepts(code) {
			return o.percent
		}
	}
	return 0
}

// New returns the service with its campaigns.
func New() http.Handler {
	checker := NewChecker([]Campaign{{"WELCOME", 4, 10}, {"SUMMER", 6, 15}, {"VIP", 8, 25}, {"BOOKS", 5, 5}, {"APP", 6, 12}})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /discount/{code}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%d\n", checker.Discount(r.PathValue("code")))
	})
	return mux
}
