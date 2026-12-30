package cloudlimit

import (
	"testing"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

func TestCost(t *testing.T) {
	if CostUSD(nil) != 0 {
		t.Fatal("empty run")
	}
	rows := []cloudlab.Usage{{Service: "S3", Attempts: 2000}}
	if got := CostUSD(rows); got != 0.01 {
		t.Fatal(got)
	}
	rows = append(rows, cloudlab.Usage{Service: "STS", Cleanup: true, Attempts: 1, ReceivedBytes: 1})
	if got := CostUSD(rows); got != 0.02 {
		t.Fatal(got)
	}
	rows = append(rows, cloudlab.Usage{Service: "DynamoDB", Operation: "Query", Attempts: 1000}, cloudlab.Usage{Service: "SQS", Attempts: 1, ReceivedBytes: 64 << 10})
	if got := CostUSD(rows); got != 0.05 {
		t.Fatal(got)
	}
}
