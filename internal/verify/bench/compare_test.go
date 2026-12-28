package bench

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
)

func TestDecisionWithKnownSamples(t *testing.T) {
	// Half of the patched values are far below and half slightly above the
	// original: the median falls a lot, but the samples overlap.
	overlapping := []float64{60, 61, 62, 63, 64, 101, 102, 103, 104, 105}
	tests := []struct {
		name          string
		base, patched series
		maxNoise      float64
		want          verify.Reason
	}{
		{"gain", series{ns: around(100)}, series{ns: around(70)}, 0, verify.ReasonAccepted},
		{"gain with fewer allocations", series{around(100), constant(64), constant(2)}, series{around(70), constant(0), constant(0)}, 0, verify.ReasonAccepted},
		{"loss", series{ns: around(100)}, series{ns: around(130)}, 0, verify.ReasonSlower},
		{"small loss", series{ns: around(100)}, series{ns: around(102)}, 0, verify.ReasonSlower},
		{"loss with less memory", series{around(100), constant(64), constant(2)}, series{around(130), constant(0), constant(0)}, 0, verify.ReasonSlower},
		{"tie", series{ns: around(100)}, series{ns: around(100)}, 0, verify.ReasonNoGain},
		{"all samples equal", series{constant(100), constant(8), constant(1)}, series{constant(100), constant(8), constant(1)}, 0, verify.ReasonNoGain},
		{"same time, less memory", series{around(100), constant(64), constant(2)}, series{around(100), constant(0), constant(0)}, 0, verify.ReasonNoGain},
		{"same time, more memory", series{around(100), constant(0), constant(0)}, series{around(100), constant(64), constant(2)}, 0, verify.ReasonNoGain},
		{"significant gain below the minimum", series{ns: around(100)}, series{ns: around(97)}, 0, verify.ReasonGainTooSmall},
		{"gain of exactly the minimum", series{ns: constant(100)}, series{ns: constant(95)}, 0, verify.ReasonAccepted},
		{"large gain that is not significant", series{ns: around(100)}, series{ns: overlapping}, 1, verify.ReasonNoGain},
		{"gain with more memory", series{around(100), constant(64), constant(1)}, series{around(70), constant(65), constant(1)}, 0, verify.ReasonWorseTradeOff},
		{"gain with new allocations", series{around(100), constant(0), constant(0)}, series{around(70), constant(0), constant(1)}, 0, verify.ReasonWorseTradeOff},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newRequest(t)
			if tt.maxNoise > 0 {
				req.Config.MaxNoise = tt.maxNoise
			}
			report := compare(t, oneTarget(tt.base, tt.patched), req)
			wantReason(t, report, tt.want)
			if report.Discarded != nil {
				t.Error("measured again without noise")
			}
			if len(report.Comparisons) != 3 {
				t.Errorf("%d comparisons, want one per metric", len(report.Comparisons))
			}
		})
	}
}

func TestOtherBenchmarksOfThePackage(t *testing.T) {
	two := func(target, other float64) *fakeRunner {
		return &fakeRunner{
			names:   []string{"BenchmarkDo", "BenchmarkOther"},
			targets: []string{"BenchmarkDo"},
			base:    map[string]series{"BenchmarkDo": {ns: around(100)}, "BenchmarkOther": {ns: around(100)}},
			patched: map[string]series{"BenchmarkDo": {ns: around(target)}, "BenchmarkOther": {ns: around(other)}},
		}
	}
	t.Run("slower", func(t *testing.T) {
		report := compare(t, two(70, 103), newRequest(t))
		wantReason(t, report, verify.ReasonWorseTradeOff)
		if !strings.Contains(report.Detail, "BenchmarkOther ns/op") {
			t.Errorf("the detail does not name the regression: %s", report.Detail)
		}
	})
	t.Run("gain only in a benchmark that does not cover", func(t *testing.T) {
		wantReason(t, compare(t, two(100, 50), newRequest(t)), verify.ReasonNoGain)
	})
	t.Run("a covering benchmark slower beats the gain of another", func(t *testing.T) {
		f := two(50, 103)
		f.targets = f.names
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonSlower)
	})
	t.Run("no gain and another one slower", func(t *testing.T) {
		report := compare(t, two(100, 150), newRequest(t))
		wantReason(t, report, verify.ReasonNoGain)
		if !strings.Contains(report.Detail, "BenchmarkOther ns/op") {
			t.Errorf("the detail does not name the regression: %s", report.Detail)
		}
	})
	t.Run("target flag", func(t *testing.T) {
		for _, c := range compare(t, two(70, 100), newRequest(t)).Comparisons {
			if c.Target != (c.Benchmark == "BenchmarkDo") {
				t.Errorf("%s: target = %v", c.Benchmark, c.Target)
			}
		}
	})
}

func TestComparisonFields(t *testing.T) {
	report := compare(t, oneTarget(
		series{around(100), constant(0), constant(0)},
		series{around(50), constant(0), constant(3)},
	), newRequest(t))
	ns, bytes, allocs := report.Comparisons[0], report.Comparisons[1], report.Comparisons[2]
	if !reflect.DeepEqual(ns.Base, around(100)) || !reflect.DeepEqual(ns.Candidate, around(50)) {
		t.Error("samples are not in the order of measurement")
	}
	if math.Abs(ns.Delta+0.5) > 1e-9 || !ns.Significant || ns.P <= 0 || ns.P > 0.001 {
		t.Errorf("ns/op: delta %v, p %v, significant %v", ns.Delta, ns.P, ns.Significant)
	}
	if bytes.Delta != 0 || bytes.P != 1 || bytes.Significant {
		t.Errorf("zero in both: delta %v, p %v, significant %v", bytes.Delta, bytes.P, bytes.Significant)
	}
	if allocs.Delta != 1 || !allocs.Significant {
		t.Errorf("zero only in the original: delta %v, significant %v", allocs.Delta, allocs.Significant)
	}
}

func TestRunsAreInterleaved(t *testing.T) {
	f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
	req := newRequest(t)
	req.Config.Count = 11
	report := compare(t, f, req)
	wantReason(t, report, verify.ReasonAccepted)

	want := []string{"base compile", "base compile", "base list", "base cover", "base cover", "patched compile"}
	for round := range 11 {
		if round%2 == 0 {
			want = append(want, "base run", "patched run")
		} else {
			want = append(want, "patched run", "base run")
		}
	}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls = %q\nwant %q", f.calls, want)
	}
	if n := len(report.Comparisons[0].Base); n != 11 {
		t.Errorf("%d samples, want 11", n)
	}
	var measured []verify.Command
	for i, cmd := range f.commands {
		if writes := strings.HasSuffix(f.calls[i], "compile"); cmd.WritableOut != writes {
			t.Errorf("%s: WritableOut = %v", f.calls[i], cmd.WritableOut)
		}
		if cmd.Timeout != req.Config.Timeout {
			t.Errorf("%s: timeout = %v", f.calls[i], cmd.Timeout)
		}
		if strings.HasSuffix(f.calls[i], " run") {
			measured = append(measured, cmd)
		}
	}
	for _, cmd := range measured {
		if !reflect.DeepEqual(cmd, measured[0]) {
			t.Errorf("runs differ: %q and %q", cmd.Args, measured[0].Args)
		}
	}
	for _, arg := range []string{"/src/pkg", "-test.benchmem=true", "-test.count=1", "-test.benchtime=200ms", "-test.run=^$"} {
		if !slices.Contains(measured[0].Args, arg) {
			t.Errorf("missing %s in %q", arg, measured[0].Args)
		}
	}
}

func TestNoise(t *testing.T) {
	wide := []float64{60, 70, 80, 90, 100, 110, 120, 130, 140, 150}
	// runs has 20 values: ten per measurement.
	runs := func(first, second []float64) series { return series{ns: slices.Concat(first, second)} }

	t.Run("second measurement replaces the first", func(t *testing.T) {
		f := oneTarget(runs(wide, around(100)), runs(around(10), around(70)))
		report := compare(t, f, newRequest(t))
		wantReason(t, report, verify.ReasonAccepted)
		if !reflect.DeepEqual(report.Comparisons[0].Base, around(100)) || !reflect.DeepEqual(report.Comparisons[0].Candidate, around(70)) {
			t.Error("samples of the two measurements were mixed")
		}
		if report.Discarded == nil || report.Discarded.Reason != verify.ReasonNoisy ||
			!reflect.DeepEqual(report.Discarded.Comparisons[0].Base, wide) || report.Discarded.Discarded != nil {
			t.Errorf("discarded = %+v", report.Discarded)
		}
	})
	t.Run("noise in the patched version", func(t *testing.T) {
		report := compare(t, oneTarget(runs(around(100), around(100)), runs(wide, around(100))), newRequest(t))
		wantReason(t, report, verify.ReasonNoGain)
		if report.Discarded == nil {
			t.Error("not measured again")
		}
	})
	t.Run("still noisy", func(t *testing.T) {
		f := oneTarget(series{ns: wide}, series{ns: around(55)})
		report := compare(t, f, newRequest(t))
		wantReason(t, report, verify.ReasonNoisy)
		if report.Discarded == nil || f.runs["base"] != 20 || f.runs["patched"] != 20 {
			t.Errorf("runs = %v, want exactly two measurements", f.runs)
		}
	})
	t.Run("in a benchmark that is not a target", func(t *testing.T) {
		f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
		f.names = append(f.names, "BenchmarkOther")
		f.base["BenchmarkOther"], f.patched["BenchmarkOther"] = series{ns: wide}, series{ns: wide}
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonNoisy)
	})
	t.Run("noise in memory is not a reason to measure again", func(t *testing.T) {
		f := oneTarget(series{ns: around(100), bytes: wide}, series{ns: around(70), bytes: wide})
		report := compare(t, f, newRequest(t))
		wantReason(t, report, verify.ReasonAccepted)
		if report.Discarded != nil {
			t.Error("measured again")
		}
	})
	t.Run("failure in the second measurement keeps the first", func(t *testing.T) {
		f := oneTarget(series{ns: wide}, series{ns: around(70)})
		f.override = func(version string, _ verify.Command, run int, exec *verify.Execution) error {
			exec.TimedOut = version == "patched" && run == 12
			return nil
		}
		report := compare(t, f, newRequest(t))
		wantReason(t, report, verify.ReasonTimeout)
		if report.Discarded == nil {
			t.Error("the first measurement was lost")
		}
	})
}

func TestClearGain(t *testing.T) {
	// Spread of 13%: from 90 to 110, with quartiles at 93.25 and 106.75.
	noisyBase := []float64{90, 91, 93, 94, 97, 103, 106, 107, 109, 110}
	overlap := around(10)
	overlap[3] = 95
	for _, tt := range []struct {
		name          string
		base, patched series
		want          verify.Reason
	}{
		{"clear", series{ns: noisyBase}, series{ns: around(10)}, verify.ReasonAccepted},
		{"separated, but the gain is too close to the noise", series{ns: noisyBase}, series{ns: around(40)}, verify.ReasonNoisy},
		{"one patched sample overlaps", series{ns: noisyBase}, series{ns: overlap}, verify.ReasonNoisy},
		{"clearly slower", series{ns: around(10)}, series{ns: noisyBase}, verify.ReasonNoisy},
		{"identical", series{ns: noisyBase}, series{ns: noisyBase}, verify.ReasonNoisy},
		{
			"memory is still judged", series{ns: noisyBase, allocs: constant(5)},
			series{ns: around(10), allocs: constant(6)}, verify.ReasonWorseTradeOff,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			report := compare(t, oneTarget(tt.base, tt.patched), newRequest(t))
			wantReason(t, report, tt.want)
			if again := report.Discarded != nil; again != (tt.want == verify.ReasonNoisy) {
				t.Errorf("measured again = %t", again)
			}
		})
	}
	t.Run("does not excuse another noisy benchmark", func(t *testing.T) {
		f := oneTarget(series{ns: noisyBase}, series{ns: around(10)})
		f.names = append(f.names, "BenchmarkOther")
		f.base["BenchmarkOther"], f.patched["BenchmarkOther"] = series{ns: noisyBase}, series{ns: noisyBase}
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonNoisy)
	})
}

func TestSpread(t *testing.T) {
	tests := []struct {
		name    string
		samples []float64
		want    float64
	}{
		{"constant", []float64{5, 5, 5, 5}, 0},
		{"zeros", []float64{0, 0, 0, 0}, 0},
		{"interpolated", []float64{4, 1, 3, 2}, 0.6}, // (3.25-1.75)/2.5
		{"one outlier", []float64{100, 100, 100, 100, 100, 100, 100, 100, 100, 9000}, 0},
		{"zero median", []float64{0, 0, 0, 4, 4}, math.Inf(1)},
	}
	for _, tt := range tests {
		if got := spread(tt.samples); math.Abs(got-tt.want) > 1e-12 && got != tt.want {
			t.Errorf("%s: spread = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestDirectionWithEqualMedians(t *testing.T) {
	base := slices.Repeat([]float64{5}, 20)
	candidate := slices.Concat(slices.Repeat([]float64{5}, 14), slices.Repeat([]float64{6}, 6))
	up, err := compareMetric("BenchmarkX", verify.MetricAllocs, false, base, candidate, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if !up.Significant || up.Delta != 0 {
		t.Fatalf("p = %v, delta = %v: the case does not test what it should", up.P, up.Delta)
	}
	if !worse(up) || better(up) {
		t.Error("more large values with the same median must be worse")
	}
	down, err := compareMetric("BenchmarkX", verify.MetricAllocs, false, candidate, base, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if worse(down) || better(down) {
		t.Error("fewer large values with the same median is neither worse nor a gain")
	}
}

// failures of commands, by version and kind.
func TestFailedCommands(t *testing.T) {
	timeout := func(e *verify.Execution) { e.TimedOut, e.ExitCode = true, 137 }
	oom := func(e *verify.Execution) { e.OOMKilled, e.ExitCode = true, 137 }
	exit := func(e *verify.Execution) { e.ExitCode, e.Stderr = 1, []byte("boom") }
	truncated := func(e *verify.Execution) { e.Truncated = true }
	tests := []struct {
		call string
		fail func(*verify.Execution)
		want verify.Reason
	}{
		{"base compile", exit, verify.ReasonBaselineUnreliable},
		{"base compile", timeout, verify.ReasonBaselineUnreliable},
		{"base list", exit, verify.ReasonBaselineUnreliable},
		{"base list", truncated, verify.ReasonBaselineUnreliable},
		{"base cover", exit, verify.ReasonBaselineUnreliable},
		{"base cover", truncated, verify.ReasonBaselineUnreliable},
		{"base run", exit, verify.ReasonBaselineUnreliable},
		{"base run", timeout, verify.ReasonBaselineUnreliable},
		{"base run", oom, verify.ReasonBaselineUnreliable},
		{"base run", truncated, verify.ReasonBaselineUnreliable},
		{"patched compile", exit, verify.ReasonBuildFailed},
		{"patched compile", timeout, verify.ReasonTimeout},
		{"patched compile", oom, verify.ReasonResourceLimit},
		{"patched run", exit, verify.ReasonTestsFailed},
		{"patched run", timeout, verify.ReasonTimeout},
		{"patched run", oom, verify.ReasonResourceLimit},
		{"patched run", truncated, verify.ReasonTestsMissing},
	}
	for _, tt := range tests {
		t.Run(tt.call+" "+string(tt.want), func(t *testing.T) {
			f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
			f.override = func(_ string, _ verify.Command, _ int, exec *verify.Execution) error {
				if f.calls[len(f.calls)-1] == tt.call {
					tt.fail(exec)
				}
				return nil
			}
			wantReason(t, compare(t, f, newRequest(t)), tt.want)
		})
	}
}

func TestOutputMustMatchTheReference(t *testing.T) {
	const line = "BenchmarkDo-8 \t     100\t        70 ns/op\t       0 B/op\t       0 allocs/op\n"
	tests := []struct{ name, output string }{
		{"empty, exit code 0", ""},
		{"only the announcement", "BenchmarkDo\n"},
		{"duplicated", line + line},
		{"unexpected benchmark", line + "BenchmarkFake-8 \t 100\t 70 ns/op\t 0 B/op\t 0 allocs/op\n"},
		{"other GOMAXPROCS", strings.Replace(line, "-8", "-4", 1)},
		{"no GOMAXPROCS suffix", strings.Replace(line, "-8", "", 1)},
		{"missing metric", "BenchmarkDo-8 \t 100\t 70 ns/op\t 0 B/op\n"},
		{"missing time", "BenchmarkDo-8 \t 100\t 0 B/op\t 0 allocs/op\n"},
		{"cut in the middle of a unit", "BenchmarkDo-8 \t 100\t 70 ns/op\t 0 B/op\t 0 allo"},
		{"cut after a number", "BenchmarkDo-8 \t 100\t 70 ns/op\t 0 B/op\t 0"},
		{"repeated unit", "BenchmarkDo-8 \t 100\t 70 ns/op\t 1 ns/op\t 0 B/op\t 0 allocs/op\n"},
		{"malformed number", strings.Replace(line, "70", "7o", 1)},
		{"not a number", strings.Replace(line, "70", "NaN", 1)},
		{"infinite", strings.Replace(line, "70", "+Inf", 1)},
		{"negative", strings.Replace(line, "70", "-70", 1)},
		{"no iterations", strings.Replace(line, "100", "0", 1)},
		{"malformed iterations", strings.Replace(line, "100", "1e2", 1)},
		{"line too long", line + strings.Repeat("x", 1<<17)},
	}
	for _, tt := range tests {
		for version, want := range map[string]verify.Reason{
			"patched": verify.ReasonTestsMissing,
			"base":    verify.ReasonBaselineUnreliable,
		} {
			t.Run(tt.name+" in "+version, func(t *testing.T) {
				f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
				f.override = func(v string, _ verify.Command, run int, exec *verify.Execution) error {
					if v == version && run == 7 {
						exec.Stdout = []byte(tt.output)
					}
					return nil
				}
				wantReason(t, compare(t, f, newRequest(t)), want)
			})
		}
	}
	t.Run("other lines are ignored", func(t *testing.T) {
		f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
		f.override = func(_ string, _ verify.Command, run int, exec *verify.Execution) error {
			if run >= 0 {
				exec.Stdout = append([]byte("hello\n    x_test.go:3: BenchmarkDo-8 1 1 ns/op\n"), exec.Stdout...)
			}
			return nil
		}
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonAccepted)
	})
}

func TestNames(t *testing.T) {
	sub := []string{"BenchmarkDo/size", "BenchmarkDo/size-64", "BenchmarkDo/a_b|c/[x]"}
	for _, procs := range []string{"", "-8", "-64"} {
		t.Run("procs"+procs, func(t *testing.T) {
			f := &fakeRunner{names: sub, targets: sub[1:2], procs: procs, base: map[string]series{}, patched: map[string]series{}}
			for _, name := range sub {
				f.base[name], f.patched[name] = series{ns: around(100)}, series{ns: around(70)}
			}
			report := compare(t, f, newRequest(t))
			wantReason(t, report, verify.ReasonAccepted)
			var got []string
			for _, c := range report.Comparisons {
				if c.Metric == verify.MetricTime {
					got = append(got, c.Benchmark)
				}
				if c.Target != (c.Benchmark == sub[1]) {
					t.Errorf("%s: target = %v", c.Benchmark, c.Target)
				}
			}
			if !slices.Equal(got, sub) {
				t.Errorf("benchmarks = %q, want %q", got, sub)
			}
		})
	}
}

func TestNoBenchmark(t *testing.T) {
	good := func() *fakeRunner { return oneTarget(series{ns: around(100)}, series{ns: around(70)}) }
	t.Run("none in the package", func(t *testing.T) {
		wantReason(t, compare(t, &fakeRunner{}, newRequest(t)), verify.ReasonNoBenchmark)
	})
	t.Run("none executes the function", func(t *testing.T) {
		f := good()
		f.targets = nil
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonNoBenchmark)
		if slices.Contains(f.calls, "patched compile") {
			t.Error("the patched version ran for nothing")
		}
	})
	t.Run("only initialization executes the function", func(t *testing.T) {
		f := good()
		f.targets, f.idle = nil, 3
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonNoBenchmark)
	})
	t.Run("initialization and benchmark execute the function", func(t *testing.T) {
		f := good()
		f.idle = 3
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonAccepted)
	})
	t.Run("function of another package", func(t *testing.T) {
		req := newRequest(t)
		req.Function = "example.com/mod/other.(*T).Do"
		wantReason(t, compare(t, good(), req), verify.ReasonNoBenchmark)
	})
	t.Run("no test files", func(t *testing.T) {
		req := newRequest(t)
		req.Base.Dir = t.TempDir()
		write(t, filepath.Join(req.Base.Dir, "pkg", "pkg.go"), fakeSource)
		wantReason(t, compare(t, good(), req), verify.ReasonNoBenchmark)
	})
	t.Run("target hides its time", func(t *testing.T) {
		f := good()
		f.override = func(_ string, _ verify.Command, _ int, exec *verify.Execution) error {
			exec.Stdout = []byte(strings.ReplaceAll(string(exec.Stdout), "ns/op", "widgets/op"))
			return nil
		}
		wantReason(t, compare(t, f, newRequest(t)), verify.ReasonNoBenchmark)
	})
}

func TestInvalidRequests(t *testing.T) {
	tests := map[string]func(*verify.BenchmarkRequest){
		"nine samples":         func(r *verify.BenchmarkRequest) { r.Config.Count = 9 },
		"zero alpha":           func(r *verify.BenchmarkRequest) { r.Config.Alpha = 0 },
		"alpha NaN":            func(r *verify.BenchmarkRequest) { r.Config.Alpha = math.NaN() },
		"alpha of one":         func(r *verify.BenchmarkRequest) { r.Config.Alpha = 1 },
		"no minimum gain":      func(r *verify.BenchmarkRequest) { r.Config.MinGain = 0 },
		"negative gain":        func(r *verify.BenchmarkRequest) { r.Config.MinGain = -0.05 },
		"no noise limit":       func(r *verify.BenchmarkRequest) { r.Config.MaxNoise = 0 },
		"infinite noise limit": func(r *verify.BenchmarkRequest) { r.Config.MaxNoise = math.Inf(1) },
		"no timeout":           func(r *verify.BenchmarkRequest) { r.Config.Timeout = 0 },
		"no benchmark time":    func(r *verify.BenchmarkRequest) { r.Config.BenchTime = "" },
		"zero benchmark time":  func(r *verify.BenchmarkRequest) { r.Config.BenchTime = "0s" },
		"zero iterations":      func(r *verify.BenchmarkRequest) { r.Config.BenchTime = "0x" },
		"no function":          func(r *verify.BenchmarkRequest) { r.Function = "" },
		"no package":           func(r *verify.BenchmarkRequest) { r.Package = "" },
		"outside the module":   func(r *verify.BenchmarkRequest) { r.Package = "../other" },
		"absolute package":     func(r *verify.BenchmarkRequest) { r.Package = "/etc" },
		"many packages":        func(r *verify.BenchmarkRequest) { r.Package = "./..." },
		"missing package":      func(r *verify.BenchmarkRequest) { r.Package = "./nope" },
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			req := newRequest(t)
			change(&req)
			f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
			report, err := New(f).Compare(t.Context(), req)
			if err == nil {
				t.Fatal("no error")
			}
			if report.Reason != verify.ReasonInternal {
				t.Errorf("reason = %s", report.Reason)
			}
			if len(f.calls) != 0 {
				t.Errorf("commands ran: %q", f.calls)
			}
		})
	}
}

func TestRunnerErrorIsNotADecision(t *testing.T) {
	broken := errors.New("sandbox is gone")
	f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
	f.override = func(version string, _ verify.Command, run int, _ *verify.Execution) error {
		if version == "patched" && run == 3 {
			return broken
		}
		return nil
	}
	report, err := New(f).Compare(t.Context(), newRequest(t))
	if !errors.Is(err, broken) || report.Reason != verify.ReasonInternal {
		t.Errorf("err = %v, reason = %s", err, report.Reason)
	}
}

func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := oneTarget(series{ns: around(100)}, series{ns: around(70)})
	f.override = func(version string, _ verify.Command, run int, exec *verify.Execution) error {
		if version == "patched" && run == 3 {
			cancel()
			// A killed container looks like this.
			exec.ExitCode, exec.TimedOut = 137, true
		}
		return nil
	}
	report, err := New(f).Compare(ctx, newRequest(t))
	if !errors.Is(err, context.Canceled) || report.Reason != verify.ReasonInternal {
		t.Errorf("err = %v, reason = %s", err, report.Reason)
	}
	if f.runs["patched"] != 4 {
		t.Errorf("%d patched runs, want none after the cancellation", f.runs["patched"])
	}
}
