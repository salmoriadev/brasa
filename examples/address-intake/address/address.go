// Package address reads Brazilian postal addresses from free-form labels.
package address

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Errors returned by Parse.
var (
	ErrFormat = errors.New("label does not contain a complete address")
	ErrState  = errors.New("unknown state")
)

// Address is a label split into its parts.
type Address struct {
	Street string `json:"street"`
	// Number is "S/N" when the building has none.
	Number     string `json:"number"`
	Unit       string `json:"unit,omitempty"`
	District   string `json:"district"`
	City       string `json:"city"`
	State      string `json:"state"`
	PostalCode string `json:"postal_code"`
}

const states = " AC AL AM AP BA CE DF ES GO MA MG MS MT PA PB PE PI PR RJ RN RO RR RS SC SE SP TO "

// Parse finds the first complete address in label:
//
//	Rua das Palmeiras, 120 - Apto 42
//	Centro - Florianópolis/SC
//	88010-120
//
// Other lines, such as the recipient or the country, may come before or after
// it. Repeated spaces are collapsed and the postal code is always returned with
// its hyphen.
func Parse(label string) (Address, error) {
	pattern := regexp.MustCompile(`(?m)^[ \t]*([^,\n]+),[ \t]*(\d+[A-Za-z]?|[Ss]/[Nn])(?:[ \t]+-[ \t]+([^\n]+))?\s*\n` +
		`\s*([^\n]+)[ \t]+-[ \t]+([^/\n]+)/([A-Za-z]{2})\s*\n` +
		`\s*(\d{5})-?(\d{3})\s*$`)
	parts := pattern.FindStringSubmatch(label)
	if parts == nil {
		return Address{}, ErrFormat
	}
	state := strings.ToUpper(parts[6])
	if !strings.Contains(states, " "+state+" ") {
		return Address{}, fmt.Errorf("%w: %s", ErrState, state)
	}
	return Address{
		Street:     clean(parts[1]),
		Number:     strings.ToUpper(parts[2]),
		Unit:       clean(parts[3]),
		District:   clean(parts[4]),
		City:       clean(parts[5]),
		State:      state,
		PostalCode: parts[7] + "-" + parts[8],
	}, nil
}

func clean(field string) string {
	return strings.Join(strings.Fields(field), " ")
}
