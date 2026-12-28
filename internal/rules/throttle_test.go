package rules

import (
	"reflect"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/finding"
)

func TestCPUThrottled(t *testing.T) {
	limits := Thresholds{MinPeriods: 100, ThrottledShare: 0.25}
	measured := func(throttled, periods int64) *finding.Throttling {
		return &finding.Throttling{Pod: "cart-1", Container: "app", Periods: periods, Throttled: throttled}
	}
	tests := map[string]struct {
		in     *finding.Throttling
		status Status
	}{
		"not measured or no limit":  {nil, StatusInsufficientData},
		"idle":                      {measured(0, 0), StatusInsufficientData},
		"few periods, all held":     {measured(99, 99), StatusInsufficientData},
		"few periods, none held":    {measured(0, 99), StatusInsufficientData},
		"more throttled than total": {measured(201, 200), StatusInsufficientData},
		"negative":                  {measured(-1, 200), StatusInsufficientData},
		"enough periods, none held": {measured(0, 100), StatusClean},
		"just below":                {measured(249, 1000), StatusClean},
		"at the threshold":          {measured(250, 1000), StatusFound},
		"always held":               {measured(100, 100), StatusFound},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			out := CPUThrottled{}.Evaluate(Input{Service: "shop/cart", Throttling: tt.in}, limits)
			if out.Rule != finding.RuleCPUThrottled || out.Status != tt.status || out.Detail == "" {
				t.Fatalf("outcome %+v, want %s", out, tt.status)
			}
			if (len(out.Findings) == 1) != (tt.status == StatusFound) {
				t.Errorf("findings %+v", out.Findings)
			}
		})
	}
	// Limits left at zero must not turn an idle container into a clean one.
	if out := (CPUThrottled{}).Evaluate(Input{Throttling: measured(0, 0)}, Thresholds{}); out.Status != StatusInsufficientData {
		t.Errorf("without limits: %+v", out)
	}
}

func TestCPUThrottledFinding(t *testing.T) {
	in := Input{Service: "shop/cart", Module: module, Throttling: &finding.Throttling{Pod: "cart-1", Container: "app", Periods: 400, Throttled: 300}}
	out := CPUThrottled{}.Evaluate(in, DefaultThresholds())
	want := finding.Finding{Rule: finding.RuleCPUThrottled, Service: "shop/cart", Resource: finding.ResourcePeriods, Share: 0.75, Samples: 400}
	want.Fingerprint = finding.Fingerprint(want)
	if len(out.Findings) != 1 || !reflect.DeepEqual(out.Findings[0], want) {
		t.Fatalf("got  %+v\nwant %+v", out.Findings, want)
	}
	for _, part := range []string{"app", "cart-1", "75.0%", "400"} {
		if !strings.Contains(out.Detail, part) {
			t.Errorf("the detail %q does not say %s", out.Detail, part)
		}
	}
	// Another pod of the same service is the same problem.
	in.Throttling.Pod = "cart-2"
	if again := (CPUThrottled{}).Evaluate(in, DefaultThresholds()); again.Findings[0].Fingerprint != want.Fingerprint {
		t.Error("the fingerprint depends on the pod")
	}
}

func TestOnlyTheFleetHasTheThrottlingRule(t *testing.T) {
	all, fleet := All(), WithThrottling()
	if len(fleet) != len(all)+1 || !reflect.DeepEqual(fleet[:len(all)], all) || fleet[len(all)].ID() != finding.RuleCPUThrottled {
		t.Errorf("rules %v and %v", all, fleet)
	}
	if d := DefaultThresholds(); d.MinPeriods <= 0 || d.ThrottledShare <= 0 {
		t.Errorf("a default is missing: %+v", d)
	}
}
