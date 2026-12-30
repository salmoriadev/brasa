package main

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// samplesOf writes slots of 200 requests whose p99 grows by a fixed factor, with
// some difference between the pairs.
func samplesOf(pairs int, factor float64, extra string) string {
	var b strings.Builder
	b.WriteString("metric_name,timestamp,metric_value,name,extra_tags\n")
	for pair := range pairs {
		base := 1 + 0.01*float64(pair%5)
		for i := range 200 {
			value := base * float64(i+1) / 100
			fmt.Fprintf(&b, "http_req_duration,1,%f,load,pair=%d&side=without\n", value, pair)
			fmt.Fprintf(&b, "http_req_duration,1,%f,load,side=with&pair=%d\n", value*factor*(1+0.001*float64(pair%3)), pair)
		}
		b.WriteString("http_req_duration,1,5000,collect,\nhttp_req_duration,1,2,collect,\nhttp_req_duration,1,999,load,\n")
	}
	return b.String() + extra
}

// even writes pairs without any difference between them.
func even(pairs int, factor float64) string {
	var b strings.Builder
	b.WriteString("metric_name,timestamp,metric_value,name,extra_tags\n")
	for pair := range pairs {
		fmt.Fprintf(&b, "http_req_duration,1,100,load,pair=%d&side=without\n", pair)
		fmt.Fprintf(&b, "http_req_duration,1,%f,load,pair=%d&side=with\n", 100*factor, pair)
		b.WriteString("http_req_duration,1,5000,collect,\nhttp_req_duration,1,2,collect,\n")
	}
	return b.String()
}

func TestVerdict(t *testing.T) {
	for name, tt := range map[string]struct{ csv, want string }{
		"no change":     {samplesOf(20, 1, ""), "below the limit"},
		"5% slower":     {samplesOf(20, 1.05, ""), "above the limit"},
		"near":          {samplesOf(20, 1.019, ""), "undecided"},
		"2.01% slower":  {even(20, 1.0201), "above the limit"},
		"few pairs":     {samplesOf(3, 1, ""), "none: fewer than 20 pairs"},
		"failed":        {samplesOf(20, 1, "http_req_failed,1,1,load,\n"), "invalid"},
		"not all sent":  {samplesOf(20, 1, "dropped_iterations,1,3,,\n"), "invalid"},
		"half a pair":   {samplesOf(20, 1, "http_req_duration,1,1,load,pair=20&side=with\nhttp_req_duration,1,1,load,pair=21&side=with\n"), "error: pair 20 is not complete"},
		"no collection": {strings.ReplaceAll(samplesOf(20, 1, ""), ",collect,", ",load,"), "error: 0 profiles"},
		"empty":         {"metric_name,metric_value,name,extra_tags\n", "error: at least 2 pairs"},
		"other file":    {"a,b\n", "error: the samples have no column"},
	} {
		s, err := read(strings.NewReader(tt.csv))
		text := ""
		if err == nil {
			text, err = s.summary()
		}
		if err != nil {
			text = "verdict                        error: " + err.Error()
		}
		if _, verdict, _ := strings.Cut(text, "verdict                        "); !strings.HasPrefix(verdict, tt.want) {
			t.Errorf("%s: %q, want %q\n%s", name, verdict, tt.want, text)
		}
	}
}

func TestStatistics(t *testing.T) {
	var values []float64
	for i := range 1000 {
		values = append(values, float64(1000-i))
	}
	if got := p99(values); got != 990 {
		t.Errorf("p99 %v", got)
	}
	if got := deviation([]float64{1, 3}); math.Abs(got-math.Sqrt2) > 1e-9 {
		t.Errorf("deviation %v", got)
	}
	for d, want := range map[float64]int{0: 20, 0.045: 41, 0.1: 200} {
		if got := needed(d); got != want {
			t.Errorf("needed(%v) = %d, want %d", d, got, want)
		}
	}
}
