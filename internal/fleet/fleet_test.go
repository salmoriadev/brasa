package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

var day = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

func regex(service, module, function string, cores float64) finding.Finding {
	return finding.Finding{
		Rule: finding.RuleRegexHot, Service: service, Module: module, Function: function,
		Stack: []string{"regexp.MustCompile", function}, Resource: finding.ResourceCPU, Share: 0.2, Samples: 100, Cores: cores,
	}
}

func process(rule finding.RuleID, resource finding.Resource, service string, cores float64) finding.Finding {
	return finding.Finding{Rule: rule, Service: service, Resource: resource, Share: 0.4, Samples: 100, Cores: cores}
}

// records saves each finding in a collection of its own, at the given time.
func records(t *testing.T, s store.Findings, at time.Time, findings ...finding.Finding) []store.Record {
	t.Helper()
	for _, f := range findings {
		f.Fingerprint = finding.Fingerprint(f)
		c := store.Collected{ID: f.Service + f.Fingerprint + at.String(), Service: f.Service, CollectedAt: at}
		if _, err := s.Record(t.Context(), c, []finding.Finding{f}); err != nil {
			t.Fatal(err)
		}
	}
	all, truncated, err := Load(t.Context(), s, 1000)
	if err != nil || truncated {
		t.Fatalf("truncated %v, error %v", truncated, err)
	}
	return all
}

func newStore() store.Findings { return memory.NewFindings(time.Now) }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestLibraryInManyServicesIsOneGroup(t *testing.T) {
	const module = "example.com/lib"
	report := New(records(t, newStore(), day,
		regex("a", module, module+".Parse", 0.5),
		regex("b", module, module+".Parse", 1.5),
		regex("c", module, module+".Parse", 0), // unknown
		regex("a", "example.com/a", "example.com/a.Own", 0.25),
	))
	if len(report.SameCode) != 2 || len(report.SamePattern) != 1 || len(report.Signals) != 0 {
		t.Fatalf("report %+v", report)
	}
	lib := report.SameCode[0]
	if !slices.Equal(lib.Services, []string{"a", "b", "c"}) || lib.KnownCores != 2 || lib.UnknownCores != 1 || lib.Places != 1 {
		t.Errorf("library group %+v", lib)
	}
	if lib.Occurrences[0].Service != "b" || lib.Occurrences[2].Cores != nil {
		t.Errorf("occurrences %+v", lib.Occurrences)
	}
	pattern := report.SamePattern[0]
	if pattern.Code != nil || pattern.Places != 2 || len(pattern.Services) != 3 || pattern.KnownCores != 2.25 || pattern.UnknownCores != 1 {
		t.Errorf("pattern group %+v", pattern)
	}
}

func TestSameNameInOtherModulesIsOtherCode(t *testing.T) {
	report := New(records(t, newStore(), day,
		regex("a", "example.com/a", "main.handle", 1),
		regex("b", "example.com/b", "main.handle", 1),
		// Without a module, each service is on its own.
		regex("c", "", "main.handle", 1),
		regex("d", "", "main.handle", 1),
	))
	if len(report.SameCode) != 4 {
		t.Errorf("%d groups, want 4", len(report.SameCode))
	}
	if len(report.SamePattern) != 1 || report.SamePattern[0].Places != 4 {
		t.Errorf("patterns %+v", report.SamePattern)
	}
}

// A deploy that renames the function leaves the old finding in the store. The
// CPU is the same, so it counts once.
func TestRenamedFunctionCountsOnce(t *testing.T) {
	s := newStore()
	records(t, s, day, regex("a", "example.com/a", "example.com/a.Old", 2), regex("b", "example.com/b", "example.com/b.Kept", 1))
	report := New(records(t, s, day.Add(time.Hour), regex("a", "example.com/a", "example.com/a.New", 2)))
	if report.Superseded != 1 || len(report.SameCode) != 2 || report.SamePattern[0].KnownCores != 3 {
		t.Fatalf("report %+v", report)
	}
	if got := report.SameCode[0].Code.Function; got != "example.com/a.New" {
		t.Errorf("first is %s", got)
	}
	if !strings.Contains(string(report.Text()), "1 old occurrence left out") {
		t.Error("the text hides the old occurrence")
	}
}

// A finding of another rule in a newer collection says nothing about this one.
func TestOtherRuleDoesNotSupersede(t *testing.T) {
	s := newStore()
	records(t, s, day, regex("a", "m", "m.F", 2))
	report := New(records(t, s, day.Add(time.Hour), process(finding.RuleGCPressure, finding.ResourceCPU, "a", 1)))
	if report.Superseded != 0 || len(report.SameCode) != 1 {
		t.Errorf("report %+v", report)
	}
}

func TestSignalsStayApart(t *testing.T) {
	alloc := finding.Finding{
		Rule: finding.RuleConcatLoop, Service: "a", Module: "m", Function: "m.G",
		Resource: finding.ResourceAlloc, Share: 0.9, Samples: 300,
	}
	throttled := process(finding.RuleCPUThrottled, finding.ResourcePeriods, "a", 9)
	mislabeled := process(finding.RuleCPUThrottled, finding.ResourceCPU, "b", 9)
	report := New(records(t, newStore(), day,
		regex("a", "m", "m.F", 1), alloc, throttled, mislabeled,
		process(finding.RuleGCPressure, finding.ResourceCPU, "a", 4),
	))
	if len(report.SameCode) != 2 || len(report.SamePattern) != 2 || len(report.Signals) != 2 {
		t.Fatalf("report %+v", report)
	}
	if first := report.SamePattern[0]; first.Rule != finding.RuleRegexHot || first.KnownCores != 1 {
		t.Errorf("first pattern %+v", first)
	}
	if concat := report.SamePattern[1]; concat.KnownCores != 0 || concat.NotCPU != 1 || concat.UnknownCores != 0 {
		t.Errorf("allocated bytes counted as CPU: %+v", concat)
	}
	if gc := report.Signals[0]; gc.Rule != finding.RuleGCPressure || gc.KnownCores != 4 {
		t.Errorf("gc %+v", gc)
	}
	if limit := report.Signals[1]; limit.KnownCores != 0 || limit.NotCPU != 2 {
		t.Errorf("periods counted as CPU: %+v", limit)
	}
}

func TestInvalidCoresAreUnknown(t *testing.T) {
	for _, cores := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		// Straight to New: a store would refuse some of them.
		f := regex("a", "m", "m.F", cores)
		report := New([]store.Record{{Fingerprint: "1", Rule: f.Rule, Occurrences: []store.Occurrence{{Finding: f, LastSeen: day}}}})
		if g := report.SamePattern[0]; g.KnownCores != 0 || g.UnknownCores != 1 {
			t.Errorf("%v: %+v", cores, g)
		}
		text := string(report.Text())
		if !strings.Contains(text, "1 unknown in 1 service") || strings.Contains(text, "0.000 cores") {
			t.Errorf("%v looks like zero:\n%s", cores, text)
		}
	}
}

func TestOrderDoesNotDependOnTheInput(t *testing.T) {
	var findings []finding.Finding
	for _, service := range []string{"a", "b", "c", "d"} {
		// Equal cores, so only the tie-break decides.
		findings = append(findings, regex(service, "m/"+service, "m/"+service+".F", 0.1), regex(service, "lib", "lib.F", 0.1),
			process(finding.RuleGCPressure, finding.ResourceCPU, service, 0.3))
	}
	all := records(t, newStore(), day, findings...)
	want := New(all)
	if len(want.SameCode[0].Services) != 4 {
		t.Errorf("first group %+v", want.SameCode[0])
	}
	if !near(want.SamePattern[0].KnownCores, 0.8) {
		t.Errorf("total %v", want.SamePattern[0].KnownCores)
	}
	for range 50 {
		rand.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
		// A finding read in two states is still one finding.
		if got := New(append(slices.Clone(all), all[0])); !reflect.DeepEqual(got, want) {
			t.Fatalf("got  %+v\nwant %+v", got, want)
		}
	}
}

func TestLoadReadsEveryState(t *testing.T) {
	s := newStore()
	all := records(t, s, day, regex("a", "m", "m.F", 1), regex("a", "m", "m.G", 1), regex("a", "m", "m.H", 1))
	lease, err := s.Acquire(t.Context(), all[0].Fingerprint, "me", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(t.Context(), lease, store.StateRejected, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(t.Context(), all[1].Fingerprint, "me", time.Hour); err != nil {
		t.Fatal(err)
	}
	if got := records(t, s, day); len(got) != 3 {
		t.Errorf("%d records, want 3", len(got))
	}
	if got, truncated, err := Load(t.Context(), s, 1); err != nil || truncated || len(got) != 3 {
		t.Errorf("one per state: %d records, truncated %v, %v", len(got), truncated, err)
	}
	if got, truncated, err := Load(t.Context(), s, 0); err != nil || !truncated || len(got) != 0 {
		t.Errorf("nothing allowed: %d records, truncated %v, %v", len(got), truncated, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Load(ctx, s, 10); !errors.Is(err, context.Canceled) {
		t.Errorf("error %v", err)
	}
}

func TestOutputEscapesNames(t *testing.T) {
	const hostile = "evil\x1b[31m\r\n\u009b\u202e\U000e0041"
	f := regex(hostile, hostile, hostile, 1)
	f.File = hostile
	report := New(records(t, newStore(), day, f, process(finding.RuleGCPressure, finding.ResourceCPU, hostile, 1)))
	report.Undecided = []Undecided{{Service: hostile, Detail: hostile}}
	text := report.Text()
	data, err := report.JSON()
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{string(text), string(data)} {
		if !strings.Contains(out, "evil") {
			t.Error("the name is missing")
		}
		for _, bad := range []string{"\x1b", "\r", "\u009b", "\u202e", "\U000e0041", "evil\n"} {
			if strings.Contains(out, bad) {
				t.Errorf("%q is in the output:\n%q", bad, out)
			}
		}
	}
	var back Report
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.SameCode[0].Code.Function != hostile {
		t.Errorf("the JSON changed the name: %q", back.SameCode[0].Code.Function)
	}
}

func TestEmptyReport(t *testing.T) {
	report := New(nil)
	report.Truncated = true
	data, err := report.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "null") {
		t.Errorf("null in\n%s", data)
	}
	if text := string(report.Text()); !strings.Contains(text, "none") || !strings.Contains(text, "INCOMPLETE") {
		t.Errorf("text\n%s", text)
	}
}

func TestFixedIsNotTheSameAsNotSeen(t *testing.T) {
	at := func(minutes int) time.Time { return day.Add(time.Duration(minutes) * time.Minute) }
	const rule = finding.RuleRegexHot
	for name, tt := range map[string]struct {
		// checked is the last complete check, in minutes. The finding was last
		// seen at 0.
		checked int
		now     int
		want    string
	}{
		"just seen":                      {0, 5, "current"},
		"missing in one round":           {5, 6, "current"},
		"missing just under the limit":   {14, 15, "current"},
		"missing for 3 rounds":           {15, 16, "fixed"},
		"fixed, then the service left":   {30, 1000, "fixed"},
		"no answer, still recent":        {0, 60, "current"},
		"no answer anymore":              {0, 61, "not seen"},
		"one missing round, then silent": {5, 100, "not seen"},
		"never checked, recent":          {-1, 30, "current"},
		"never checked, old":             {-1, 100, "not seen"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore()
			all := records(t, s, at(0), regex("a", "m", "m.F", 1), regex("other", "m", "m.F", 2))
			// The other service has news all the time, and must not change.
			checks := func(service string, minutes int) {
				if err := s.SaveChecks(t.Context(), store.Collected{ID: "x", Service: service, CollectedAt: at(minutes)}, []finding.RuleID{rule}); err != nil {
					t.Fatal(err)
				}
			}
			if tt.checked >= 0 {
				checks("a", tt.checked)
			}
			all = append(all, records(t, s, at(tt.now), regex("other", "m", "m.F", 2))...)
			checks("other", tt.now)
			loaded, err := LoadChecks(t.Context(), s, all)
			if err != nil {
				t.Fatal(err)
			}
			report := NewAt(all, loaded, at(tt.now))
			got := "current"
			switch {
			case len(report.Fixed) == 1 && len(report.NotSeen) == 0:
				got = "fixed"
			case len(report.NotSeen) == 1 && len(report.Fixed) == 0:
				got = "not seen"
			case len(report.Fixed)+len(report.NotSeen) > 0:
				t.Fatalf("fixed %+v, not seen %+v", report.Fixed, report.NotSeen)
			}
			if got != tt.want {
				t.Errorf("%s, want %s", got, tt.want)
			}
			cores := 2.0
			if tt.want == "current" {
				cores = 3
			}
			if len(report.SameCode) != 1 || !near(report.SameCode[0].KnownCores, cores) || !near(report.SamePattern[0].KnownCores, cores) {
				t.Errorf("groups %+v, want %v cores", report.SameCode, cores)
			}
			for text, want := range map[string]bool{"Fixed: ": got == "fixed", "Not seen: ": got == "not seen"} {
				if strings.Contains(string(report.Text()), text) != want {
					t.Errorf("text %q shown = %t:\n%s", text, !want, report.Text())
				}
			}
		})
	}
}

func TestACheckOfAnotherRuleSaysNothing(t *testing.T) {
	s := newStore()
	all := records(t, s, day, regex("a", "m", "m.F", 1))
	checks := Checks{"a": {finding.RuleGCPressure: day.Add(30 * time.Minute)}}
	if r := NewAt(all, checks, day.Add(31*time.Minute)); len(r.Fixed)+len(r.NotSeen) != 0 || len(r.SameCode) != 1 {
		t.Errorf("report %+v", r)
	}
}
