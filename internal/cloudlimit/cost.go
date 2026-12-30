package cloudlimit

import "github.com/salmoriadev/brasa/internal/cloudlab"

// CostUSD rounds the combined estimate up once to whole cents. See README.md
// for the regional rates, lab schema assumptions and safety margins.
func CostUSD(rows []cloudlab.Usage) float64 {
	var nano int64
	for _, u := range rows {
		nano += cost(u)
	}
	return float64((nano+9_999_999)/10_000_000) / 100
}

// Integer billionths of a dollar keep budget comparisons exact.
func cost(u cloudlab.Usage) int64 {
	payload := u.SentBytes + u.ReceivedBytes
	nano := (payload + 4) / 5 // $0.20 per decimal GB including storage
	switch u.Service {
	case "S3":
		nano += 5000 * u.Attempts
	case "SQS":
		nano += 400 * (2*u.Attempts + payload/(64<<10))
	case "DynamoDB":
		switch u.Operation {
		case "Query":
			nano += 257 * 125 * u.Attempts
		case "GetItem":
			nano += 100 * 125 * u.Attempts
		default:
			nano += 16 * 625 * u.Attempts
		}
	case "STS", "FreeTier":
		// Identity and plan verification.
	default:
		return cloudlab.MaxUSD*1_000_000_000 + 1
	}
	return nano
}
