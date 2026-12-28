package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile/profiletest"
	"github.com/salmoriadev/brasa/internal/rules"
)

const examplesModule = "github.com/salmoriadev/brasa/examples/"

func profilePath(service, kind string) string {
	return filepath.Join("..", "..", "testdata", "profiles", service, kind+".pb.gz")
}

func sourcePath(service string) string { return filepath.Join("..", "..", "examples", service) }

// brasa runs the command and checks the exit code.
func brasa(t *testing.T, want int, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	if code := run(t.Context(), append([]string{"analyze"}, args...), &out, &errs); code != want {
		t.Fatalf("analyze %q = %d, want %d\nstdout: %s\nstderr: %s", args, code, want, out.String(), errs.String())
	}
	return out.String(), errs.String()
}

func analyzeJSON(t *testing.T, args ...string) analysis {
	t.Helper()
	out, _ := brasa(t, exitOK, append(args, "-format", "json")...)
	var report analysis
	decoder := json.NewDecoder(strings.NewReader(out))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&report); err != nil {
		t.Fatalf("decode %s: %v", out, err)
	}
	return report
}

func statuses(report analysis) map[finding.RuleID]rules.Status {
	got := map[finding.RuleID]rules.Status{}
	for _, r := range report.Rules {
		got[r.Rule] = r.Status
	}
	return got
}

func writeProfile(t *testing.T, p *pprof.Profile) string {
	t.Helper()
	var buf bytes.Buffer
	if err := p.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return writeFile(t, filepath.Join(t.TempDir(), "p.pb.gz"), buf.String())
}

func writeFile(t *testing.T, name, data string) string {
	t.Helper()
	if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// The calibration services, with the default thresholds. Garbage collection is
// a true symptom of the other two defects as well, see examples/README.md.
func TestAnalyzeRealProfiles(t *testing.T) {
	type found struct {
		Rule                        finding.RuleID
		Function, File, Fingerprint string
	}
	const (
		yes     = rules.StatusFound
		no      = rules.StatusClean
		unknown = rules.StatusInsufficientData
	)
	tests := []struct {
		service string
		// Statuses of regex-hot, concat-loop and gc-pressure.
		withSource, withoutSource [3]rules.Status
		want                      []found
	}{
		{"address-intake", [3]rules.Status{yes, no, yes}, [3]rules.Status{yes, unknown, yes}, []found{
			{finding.RuleRegexHot, examplesModule + "address-intake/address.Parse", "address/address.go", "427efaa820ca43644369026748d93596e6ac2c517ac9e8130a3ccc38d6ce74a0"},
			{finding.RuleGCPressure, "", "", "6a9f7741f1bed27737f492f9851324d5cbe0cc83fd77a86b6376503b12bb4c63"},
		}},
		{"invoice-export", [3]rules.Status{no, yes, yes}, [3]rules.Status{no, unknown, yes}, []found{
			{finding.RuleConcatLoop, examplesModule + "invoice-export/invoice.Render", "invoice/invoice.go", "cbc5d3a09b3c6c7eaccdd7d80a07d392d5d0eb1e0eaaf50ab51b3a57dc1dc16d"},
			{finding.RuleGCPressure, "", "", "604bf16e51d4d306d7c628d3e07c9728ea3dab3e6f278316b58424f23aae0a3a"},
		}},
		{"product-search", [3]rules.Status{no, no, yes}, [3]rules.Status{no, unknown, yes}, []found{
			{finding.RuleGCPressure, "", "", "1245e70241d853b9bee8d396be87f2cee4036fb36a47e57bd8006149a71c1ac3"},
		}},
		{"shipping-quote", [3]rules.Status{no, no, no}, [3]rules.Status{no, unknown, no}, nil},
	}
	check := func(t *testing.T, report analysis, status [3]rules.Status, want []found) {
		t.Helper()
		var got [3]rules.Status
		for i, r := range report.Rules {
			got[i] = r.Status
			if r.Status == unknown && r.Detail == "" {
				t.Errorf("%s does not explain why data is insufficient", r.Rule)
			}
		}
		if got != status {
			t.Errorf("statuses = %v, want %v", got, status)
		}
		var list []found
		for _, f := range report.Findings {
			list = append(list, found{f.Rule, f.Function, f.File, f.Fingerprint})
		}
		if !slices.Equal(list, want) {
			t.Errorf("findings = %+v\nwant %+v", list, want)
		}
		if !slices.IsSortedFunc(report.Findings, func(a, b finding.Finding) int {
			return cmp.Compare(b.Share, a.Share)
		}) {
			t.Error("findings are not sorted by share")
		}
	}
	for _, tt := range tests {
		t.Run(tt.service, func(t *testing.T) {
			args := []string{"-service", tt.service, "-cpu", profilePath(tt.service, "cpu"), "-heap", profilePath(tt.service, "heap")}
			module := examplesModule + tt.service

			report := analyzeJSON(t, append(args, "-source", sourcePath(tt.service))...)
			if report.Service != tt.service || report.Module != module || report.Thresholds != rules.DefaultThresholds() {
				t.Errorf("unexpected header: %+v", report)
			}
			check(t, report, tt.withSource, tt.want)

			// Without the source, concat-loop cannot decide. The fingerprints
			// stay the same, and the file is the path that was recorded.
			report = analyzeJSON(t, append(args, "-module", module)...)
			for i, f := range report.Findings {
				if f.Rule == finding.RuleRegexHot {
					if !strings.HasSuffix(f.File, "/address/address.go") {
						t.Errorf("recorded file = %q", f.File)
					}
					report.Findings[i].File = "address/address.go"
				}
			}
			want := slices.DeleteFunc(slices.Clone(tt.want), func(f found) bool { return f.Rule == finding.RuleConcatLoop })
			check(t, report, tt.withoutSource, want)
		})
	}
}

func TestAnalyzeText(t *testing.T) {
	const service = "invoice-export"
	args := []string{"-service", service, "-cpu", profilePath(service, "cpu")}
	out, stderr := brasa(t, exitOK, append(args, "-source", sourcePath(service))...)
	concat, gc := strings.Index(out, "1. concat-loop: 33.0% of sampled CPU time"), strings.Index(out, "2. gc-pressure: 31.3%")
	if concat < 0 || gc < concat {
		t.Errorf("findings are missing or out of order:\n%s", out)
	}
	for _, want := range []string{"invoice.Render\n", "invoice/invoice.go:40\n", "regex-hot     clean\n", "heap profile not used: not collected"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "INSUFFICIENT") || stderr != "" {
		t.Errorf("unexpected warning:\n%s%s", out, stderr)
	}
}

func TestInsufficientDataNeverLooksClean(t *testing.T) {
	const service = "shipping-quote"
	out, _ := brasa(t, exitOK, "-service", service, "-cpu", profilePath(service, "cpu"))
	for _, want := range []string{"concat-loop   INSUFFICIENT DATA  the source is needed", "1 of 3 rules had insufficient data. This is not a clean result."} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}

	few := writeProfile(t, profiletest.CPU(profiletest.S(199, "main.work", "main.main")))
	report := analyzeJSON(t, "-service", "s", "-cpu", few, "-source", sourcePath(service))
	for rule, status := range statuses(report) {
		if status != rules.StatusInsufficientData {
			t.Errorf("%s with 199 samples: %s", rule, status)
		}
	}
	// A heap profile given as a CPU profile has nothing to say about CPU.
	report = analyzeJSON(t, "-service", service, "-cpu", profilePath(service, "heap"))
	if got := statuses(report)[finding.RuleGCPressure]; got != rules.StatusInsufficientData {
		t.Errorf("gc-pressure from a heap profile: %s", got)
	}
}

func TestAnalyzeHeapOnly(t *testing.T) {
	const service = "invoice-export"
	report := analyzeJSON(t, "-service", service, "-heap", profilePath(service, "heap"), "-source", sourcePath(service))
	if len(report.Findings) != 1 || report.Findings[0].Rule != finding.RuleConcatLoop || report.Findings[0].Resource != finding.ResourceAlloc {
		t.Errorf("findings = %+v", report.Findings)
	}
}

func TestAnalyzeJSONShape(t *testing.T) {
	const service = "shipping-quote"
	args := []string{"-service", service, "-cpu", profilePath(service, "cpu"), "-format", "json"}
	out, _ := brasa(t, exitOK, args...)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(out), &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"service", "module", "thresholds", "rules", "findings"} {
		if _, ok := fields[name]; !ok {
			t.Errorf("no field %q", name)
		}
	}
	if len(fields) != 5 || string(fields["findings"]) != "[]" || string(fields["module"]) != `""` {
		t.Errorf("unexpected shape: %s", out)
	}
	if again, _ := brasa(t, exitOK, args...); again != out {
		t.Error("the same input gave another output")
	}

	// Decoding and encoding again loses nothing.
	const defective = "address-intake"
	args = []string{"-service", defective, "-cpu", profilePath(defective, "cpu"), "-source", sourcePath(defective)}
	report := analyzeJSON(t, args...)
	encoded, err := analysisJSON(report)
	if err != nil {
		t.Fatal(err)
	}
	if out, _ = brasa(t, exitOK, append(args, "-format", "json")...); out != string(encoded) {
		t.Errorf("round trip changed the output:\n%s\n%s", out, encoded)
	}
}

func TestAnalyzeThresholdFlags(t *testing.T) {
	const service = "address-intake"
	args := []string{"-service", service, "-cpu", profilePath(service, "cpu"), "-source", sourcePath(service)}
	report := analyzeJSON(t, append(args, "-regex-share", "0.9", "-concat-share", "0", "-gc-share", "1", "-min-samples", "1")...)
	want := rules.DefaultThresholds()
	want.MinSamples, want.RegexShare, want.ConcatShare, want.GCShare = 1, 0.9, 0, 1
	if report.Thresholds != want {
		t.Errorf("thresholds = %+v, want %+v", report.Thresholds, want)
	}
	if len(report.Findings) != 0 {
		t.Errorf("findings above the thresholds: %+v", report.Findings)
	}
}

func TestAnalyzeUsageErrors(t *testing.T) {
	cpu := profilePath("shipping-quote", "cpu")
	valid := []string{"-service", "s", "-cpu", cpu}
	tests := map[string][]string{
		"no arguments":       nil,
		"no profile":         {"-service", "s"},
		"no service":         {"-cpu", cpu},
		"unknown flag":       append(slices.Clone(valid), "-nope"),
		"flag without value": append(slices.Clone(valid), "-heap"),
		"extra argument":     append(slices.Clone(valid), "extra"),
		"unknown format":     append(slices.Clone(valid), "-format", "yaml"),
		"no samples":         append(slices.Clone(valid), "-min-samples", "0"),
		"negative samples":   append(slices.Clone(valid), "-min-samples", "-1"),
	}
	for _, name := range []string{"-regex-share", "-concat-share", "-gc-share"} {
		for _, value := range []string{"-0.1", "1.1", "NaN", "Inf", "-Inf", "x", ""} {
			tests[name+"="+value] = append(slices.Clone(valid), name+"="+value)
		}
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			stdout, stderr := brasa(t, exitUsage, args...)
			if stdout != "" || strings.Count(stderr, "\n") != 1 {
				t.Errorf("stdout = %q, stderr = %q; want one line, in stderr", stdout, stderr)
			}
		})
	}
}

func TestAnalyzeHelp(t *testing.T) {
	stdout, stderr := brasa(t, exitOK, "-h")
	if !strings.Contains(stdout, "-regex-share") || stderr != "" {
		t.Errorf("stdout = %q, stderr = %q", stdout, stderr)
	}
}

func TestAnalyzeInputErrors(t *testing.T) {
	cpu := profilePath("shipping-quote", "cpu")
	data, err := os.ReadFile(cpu)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	corrupt := writeFile(t, filepath.Join(dir, "corrupt"), string(data[:len(data)/2]))
	text := writeFile(t, filepath.Join(dir, "text"), "not a profile")
	missing := filepath.Join(dir, "missing")
	noModule := t.TempDir()
	writeFile(t, filepath.Join(noModule, "go.mod"), "go 1.27\n")
	// The module file is a link that leaves the source.
	escaping := t.TempDir()
	target, err := filepath.Abs(filepath.Join(sourcePath("shipping-quote"), "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(escaping, "go.mod")); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"missing CPU":          {"-cpu", missing},
		"missing heap":         {"-cpu", cpu, "-heap", missing},
		"truncated":            {"-cpu", corrupt},
		"text":                 {"-heap", text},
		"directory":            {"-cpu", dir},
		"missing source":       {"-cpu", cpu, "-source", missing},
		"source is a file":     {"-cpu", cpu, "-source", text},
		"source has no go.mod": {"-cpu", cpu, "-source", dir},
		"go.mod has no module": {"-cpu", cpu, "-source", noModule},
		"go.mod is outside":    {"-cpu", cpu, "-source", escaping},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr := brasa(t, exitError, append(args, "-service", "s")...)
			if stdout != "" || stderr == "" {
				t.Errorf("stdout = %q, stderr = %q; want only an error", stdout, stderr)
			}
		})
	}
	// With the module known, the source does not need a go.mod.
	if got := analyzeJSON(t, "-service", "s", "-cpu", cpu, "-source", dir, "-module", "example.com/m").Module; got != "example.com/m" {
		t.Errorf("module = %q", got)
	}
}

func TestReadModule(t *testing.T) {
	for data, want := range map[string]string{
		"module example.com/a\n":                        "example.com/a",
		"// comment\n\nmodule \"example.com/b\" // x\n": "example.com/b",
		"module `example.com/c`":                        "example.com/c",
	} {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "go.mod"), data)
		if got, err := readModule(os.DirFS(dir)); err != nil || got != want {
			t.Errorf("%q: %q, %v; want %q", data, got, err, want)
		}
	}
}

// A profile chooses the names it has. None may reach the terminal as it is.
func TestAnalyzeEscapesControlCharacters(t *testing.T) {
	// No "[": the reader takes it for generic arguments and drops the rest.
	const hostile = "main.evil\x1bc\r\n\a\u009b31m\u202e\U000e0041"
	p := writeProfile(t, profiletest.CPU(profiletest.S(500, "regexp.Compile", hostile+"@/src/\x1b]0;x\a.go:3")))
	args := []string{"-service", "s\x1b[1m", "-cpu", p}
	text, _ := brasa(t, exitOK, args...)
	encoded, _ := brasa(t, exitOK, append(args, "-format", "json")...)
	for format, out := range map[string]string{"text": text, "json": encoded} {
		if !strings.Contains(out, "main.evil") {
			t.Fatalf("%s: the finding is missing:\n%q", format, out)
		}
		for _, r := range out {
			if r != '\n' && !unicode.IsPrint(r) {
				t.Errorf("%s has %U:\n%q", format, r, out)
			}
		}
	}
	if !strings.Contains(text, `main.evil\x1bc\r\n\a\u009b31m\u202e\U000e0041`) || strings.Count(text, "main.evil") != 2 {
		t.Errorf("the name is not shown escaped, in one line:\n%s", text)
	}
	// Programs still get the real name.
	report := analyzeJSON(t, args...)
	if len(report.Findings) != 1 || !strings.Contains(report.Findings[0].Function, "\u009b31m\u202e\U000e0041") {
		t.Errorf("findings = %+v", report.Findings)
	}
}

func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"main.(*T).Ação": "main.(*T).Ação",
		"a\x1bb":         `a\x1bb`,
		"a\nb'\"":        `a\nb'"`,
		"\xff\u0085":     `\xff\u0085`,
	} {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q, want %q", in, got, want)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestAnalyzeReportsOutputAndInterruption(t *testing.T) {
	args := []string{"analyze", "-service", "s", "-cpu", profilePath("shipping-quote", "cpu")}
	var stdout, stderr bytes.Buffer
	if code := run(t.Context(), args, brokenWriter{}, &stderr); code != exitError {
		t.Errorf("exit code with a broken output = %d", code)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if code := run(ctx, args, &stdout, &stderr); code != exitError || stdout.Len() != 0 {
		t.Errorf("exit code after an interruption = %d, stdout = %q", code, stdout.String())
	}
}

func TestAnalyzeSortsAcrossRules(t *testing.T) {
	p := writeProfile(t, profiletest.CPU(
		profiletest.S(200, "regexp.Compile", "main.small"),
		profiletest.S(500, "runtime.gcBgMarkWorker"),
		profiletest.S(300, "regexp.Compile", "main.large"),
	))
	report := analyzeJSON(t, "-service", "s", "-cpu", p)
	var shares []float64
	for _, f := range report.Findings {
		shares = append(shares, f.Share)
	}
	if want := []float64{0.5, 0.3, 0.2}; !reflect.DeepEqual(shares, want) {
		t.Errorf("shares = %v, want %v", shares, want)
	}
	for _, r := range report.Rules {
		if r.Findings != nil {
			t.Errorf("%s repeats its findings", r.Rule)
		}
	}
}
