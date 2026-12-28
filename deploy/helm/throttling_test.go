package helm

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/rules"
)

// TestThrottlingInCluster applies the rule to what a collector measured in a real
// cluster. throttling-test.sh runs it, with the log of the collector and what to
// expect from each service, such as "shop/a=found shop/b=clean".
func TestThrottlingInCluster(t *testing.T) {
	name := os.Getenv("BRASA_COLLECTOR_LOG")
	if name == "" {
		t.Skip("only for throttling-test.sh")
	}
	file, err := os.Open(name) //nolint:gosec // chosen by whoever runs the test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	last := map[string]*finding.Throttling{}
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		var line struct {
			Msg, Service string
			Throttling   *finding.Throttling
		}
		// The log of the Kubernetes library is not JSON.
		if json.Unmarshal(lines.Bytes(), &line) == nil && line.Msg == "collected" {
			last[line.Service] = line.Throttling
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	for want := range strings.FieldsSeq(os.Getenv("BRASA_EXPECT")) {
		service, status, _ := strings.Cut(want, "=")
		measured, collected := last[service]
		out := rules.CPUThrottled{}.Evaluate(rules.Input{Service: service, Throttling: measured}, rules.DefaultThresholds())
		t.Logf("%s: %s: %s", service, out.Status, out.Detail)
		if !collected || string(out.Status) != status {
			t.Errorf("%s: collected %t, status %s, want %s", service, collected, out.Status, status)
		}
	}
}
