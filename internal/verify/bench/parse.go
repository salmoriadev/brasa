package bench

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"golang.org/x/perf/benchfmt"

	"github.com/salmoriadev/brasa/internal/verify"
)

// metrics are the units the gate compares, in report order.
var metrics = []verify.Metric{verify.MetricTime, verify.MetricBytes, verify.MetricAllocs}

// sample is the measurement of one benchmark in one run.
type sample map[verify.Metric]float64

// output is what one run of a test binary reported.
type output struct {
	// announced has the names printed when each benchmark starts, which
	// -test.v prints without the GOMAXPROCS suffix.
	announced map[string]bool
	// names has the reported names, in order and as printed.
	names   []string
	results map[string]sample
}

// parseOutput reads the standard output of a benchmark run made with -test.v.
// Syntax is left to benchfmt. On top of it, a result that is repeated, is not a
// finite non-negative number or repeats a unit is an error, never a sample.
func parseOutput(stdout []byte) (output, error) {
	out := output{announced: map[string]bool{}, results: map[string]sample{}}
	for line := range bytes.Lines(stdout) {
		name := strings.TrimRight(string(line), "\r\n")
		if strings.HasPrefix(name, "Benchmark") && !strings.ContainsAny(name, " \t") {
			out.announced[name] = true
		}
	}
	reader := benchfmt.NewReader(bytes.NewReader(stdout), "stdout")
	for reader.Scan() {
		switch record := reader.Result().(type) {
		case *benchfmt.SyntaxError:
			return output{}, fmt.Errorf("malformed result: %w", record)
		case *benchfmt.Result:
			// benchfmt drops the prefix from the name.
			name := "Benchmark" + string(record.Name)
			if _, ok := out.results[name]; ok {
				return output{}, fmt.Errorf("duplicated result for %s", name)
			}
			s, err := readSample(record)
			if err != nil {
				return output{}, fmt.Errorf("malformed result for %s: %w", name, err)
			}
			out.names = append(out.names, name)
			out.results[name] = s
		}
	}
	if err := reader.Err(); err != nil {
		return output{}, fmt.Errorf("unreadable output: %w", err)
	}
	return out, nil
}

func readSample(r *benchfmt.Result) (sample, error) {
	if r.Iters < 1 {
		return nil, fmt.Errorf("%d iterations", r.Iters)
	}
	seen := map[string]bool{}
	s := sample{}
	for _, v := range r.Values {
		// benchfmt converts ns/op to sec/op and keeps the printed value.
		value, unit := v.Value, v.Unit
		if v.OrigUnit != "" {
			value, unit = v.OrigValue, v.OrigUnit
		}
		if seen[unit] {
			return nil, fmt.Errorf("unit %s repeated", unit)
		}
		seen[unit] = true
		switch m := verify.Metric(unit); m {
		case verify.MetricTime, verify.MetricBytes, verify.MetricAllocs:
			if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
				return nil, fmt.Errorf("invalid %s value %v", unit, value)
			}
			s[m] = value
		}
	}
	return s, nil
}

var procsSuffix = regexp.MustCompile(`-[1-9][0-9]*$`)

// commonSuffix finds the GOMAXPROCS suffix ("-8", or "" when it is 1) shared
// by every result. The announced names settle what the results alone cannot: in
// BenchmarkParse/size-64, the number may belong to the benchmark.
func (o output) commonSuffix() (string, error) {
	if len(o.names) == 0 {
		return "", nil
	}
	for _, suffix := range []string{"", procsSuffix.FindString(o.names[0])} {
		matches := true
		for _, name := range o.names {
			bare, ok := strings.CutSuffix(name, suffix)
			if !ok || !o.announced[bare] {
				matches = false
				break
			}
		}
		if matches {
			return suffix, nil
		}
	}
	return "", errors.New("results do not match the benchmarks that started")
}

// reference is what every measured run must report, taken from the original
// version alone.
type reference struct {
	// names are in execution order, without the GOMAXPROCS suffix.
	names  []string
	suffix string
	// metrics has the units each benchmark reports. It is nil until the first
	// measured run of the original version.
	metrics map[string][]verify.Metric
}

// learnMetrics records which units each benchmark reports.
func (r *reference) learnMetrics(out output) {
	r.metrics = map[string][]verify.Metric{}
	for _, name := range r.names {
		for _, m := range metrics {
			if _, ok := out.results[name+r.suffix][m]; ok {
				r.metrics[name] = append(r.metrics[name], m)
			}
		}
	}
}

// check says how out differs from the reference, or returns nil when every
// expected result is there exactly once and nothing else is.
func (r *reference) check(out output) error {
	for _, name := range r.names {
		s, ok := out.results[name+r.suffix]
		if !ok {
			return fmt.Errorf("%s did not report a result", name)
		}
		for _, m := range r.metrics[name] {
			if _, ok := s[m]; !ok {
				return fmt.Errorf("%s did not report %s", name, m)
			}
		}
		if r.metrics != nil && len(s) != len(r.metrics[name]) {
			return fmt.Errorf("%s reported a unit the original version does not", name)
		}
	}
	if len(out.results) != len(r.names) {
		known := map[string]bool{}
		for _, name := range r.names {
			known[name+r.suffix] = true
		}
		for _, name := range out.names {
			if !known[name] {
				return fmt.Errorf("unexpected result for %s", name)
			}
		}
	}
	return nil
}
