package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

const examplesModule = "github.com/salmoriadev/brasa/examples/"

var (
	realProfiles = filepath.Join("..", "..", "testdata", "profiles")
	realServices = []string{"address-intake", "invoice-export", "product-search", "shipping-quote"}
)

func sourceOf(service string) string { return filepath.Join("..", "..", "examples", service) }

// withSources are the flags that give the source and the module of every example.
func withSources(args ...string) []string {
	for _, service := range realServices {
		args = append(args, "-source", sourceOf(service), "-module", service+"="+examplesModule+service)
	}
	return args
}

func reportOf(t *testing.T, args ...string) fleet.Report {
	t.Helper()
	var out bytes.Buffer
	if err := run(t.Context(), append(args, "-format=json"), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var report fleet.Report
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

// checkReal checks what is known about the example services, see
// examples/README.md. The healthy one, shipping-quote, must have no finding.
func checkReal(t *testing.T, report fleet.Report) {
	t.Helper()
	functions := map[finding.RuleID]string{}
	for _, g := range report.SameCode {
		functions[g.Rule] = g.Code.Function
		if g.UnknownCores != 0 || g.KnownCores <= 0 {
			t.Errorf("%s has no cores: %+v", g.Rule, g)
		}
	}
	if len(report.SameCode) != 2 ||
		functions[finding.RuleRegexHot] != examplesModule+"address-intake/address.Parse" ||
		functions[finding.RuleConcatLoop] != examplesModule+"invoice-export/invoice.Render" {
		t.Errorf("same code: %v", functions)
	}
	if len(report.SamePattern) != 2 || report.SamePattern[0].KnownCores < report.SamePattern[1].KnownCores {
		t.Errorf("patterns %+v", report.SamePattern)
	}
	if len(report.Signals) != 1 || !slices.Equal(report.Signals[0].Services, realServices[:3]) {
		t.Errorf("signals %+v", report.Signals)
	}
}

func TestRealProfilesFromDirectory(t *testing.T) {
	report := reportOf(t, withSources("-profiles", realProfiles)...)
	checkReal(t, report)
	if len(report.Undecided) != 0 {
		t.Errorf("undecided %+v", report.Undecided)
	}
}

func TestMissingSourceIsNotClean(t *testing.T) {
	report := reportOf(t, "-profiles", realProfiles)
	if len(report.Undecided) != len(realServices) {
		t.Fatalf("undecided %+v", report.Undecided)
	}
	for i, u := range report.Undecided {
		if u.Service != realServices[i] || u.Rule != finding.RuleConcatLoop || u.Detail == "" {
			t.Errorf("undecided %+v", u)
		}
	}
	// Having the source is not enough when the module of the service is unknown.
	if again := reportOf(t, "-profiles", realProfiles, "-source", sourceOf("invoice-export")); len(again.Undecided) != len(realServices) {
		t.Errorf("the source was used without knowing the module: %+v", again)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"-profiles", realProfiles}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "This is not a clean result.\n  address-intake, concat-loop:") {
		t.Errorf("text\n%s", out.String())
	}
}

func TestDamagedServiceDoesNotHideTheOthers(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "good"), os.DirFS(filepath.Join(realProfiles, "address-intake"))); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "good", "metadata.json")); err != nil { // it is optional
		t.Fatal(err)
	}
	for name, data := range map[string]string{"damaged/cpu.pb.gz": "garbage", "empty/notes.txt": "", "badtime/metadata.json": "{", ".hidden/x": ""} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A link must not lead to a file outside the directory.
	outside, err := filepath.Abs(filepath.Join(realProfiles, "address-intake", "cpu.pb.gz"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "linked"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linked", "cpu.pb.gz")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = run(t.Context(), []string{"-profiles", dir}, &out, io.Discard)
	if err == nil {
		t.Fatal("no error")
	}
	for _, service := range []string{"damaged", "empty", "badtime", "linked"} {
		if !strings.Contains(err.Error(), `service "`+service+`"`) || !strings.Contains(out.String(), service+", every rule:") {
			t.Errorf("%s is not reported: %v", service, err)
		}
	}
	if !strings.Contains(out.String(), "1. regex-hot") || strings.Contains(out.String(), "hidden") {
		t.Errorf("text\n%s", out.String())
	}
}

func TestDirectoryErrors(t *testing.T) {
	for name, args := range map[string][]string{
		"missing":         {"-profiles", filepath.Join(t.TempDir(), "none")},
		"empty":           {"-profiles", t.TempDir()},
		"unknown service": {"-profiles", realProfiles, "-module", "other=example.com/other"},
		"missing source":  {"-profiles", realProfiles, "-source", t.TempDir()},
		"repeated source": {"-profiles", realProfiles, "-source", sourceOf("invoice-export"), "-source", sourceOf("invoice-export")},
	} {
		var out bytes.Buffer
		if err := run(t.Context(), args, &out, io.Discard); err == nil || out.Len() > 0 {
			t.Errorf("%s: error %v, output %q", name, err, out.String())
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := run(ctx, []string{"-profiles", realProfiles}, io.Discard, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("interrupted: %v", err)
	}
}

func TestParseRefusesBadValues(t *testing.T) {
	for _, args := range [][]string{
		{"extra"},
		{"-unknown"},
		{"-profiles="},
		{"-profiles=a", "-moto-endpoint=http://127.0.0.1:5000"},
		{"-test-storage=a", "-dynamodb-endpoint=x"},
		{"-profiles=a", "-test-storage=b"},
		{"-profiles=a", "-concurrency=3"},
		{"-profiles=a", "-format=xml"},
		{"-profiles=a", "-module=a"},
		{"-profiles=a", "-module=a=b", "-module=a=c"},
		{"-format=json"},
		{"-module=a=b"},
		{"-concurrency=0"},
		{"-concurrency=100"},
		{"-visibility=1s"},
		{"-visibility=2h"},
		{"-report", "-profiles=a"},
		{"-report", "-test-storage=a"},
		{"-report", "-resend-dead=1"},
		{"-report", "-concurrency=2"},
		{"-report", "-format=xml"},
		{"-report", "-module=a=b"},
		{"-resend-dead=0"},
		{"-resend-dead=-1"},
		{"-resend-dead=10001"},
		{"-resend-dead=1", "-profiles=a"},
		{"-resend-dead=1", "-test-storage=a"},
		{"-resend-dead=1", "-concurrency=2"},
	} {
		if _, err := parse(args, io.Discard); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	c, err := parse([]string{"-concurrency=3", "-visibility=2m", "-source=a", "-source=b", "-test-storage=d"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.concurrency != 3 || c.visibility != 2*time.Minute || !slices.Equal(c.sources, []string{"a", "b"}) || c.testStorage != "d" {
		t.Errorf("config %+v", c)
	}
}

func TestRunStopsWithoutStorage(t *testing.T) {
	if err := run(t.Context(), nil, io.Discard, io.Discard); !errors.Is(err, errNoStorage) {
		t.Errorf("error %v", err)
	}
}

func TestTestStorageStartsAndStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	var log bytes.Buffer
	if err := run(ctx, []string{"-test-storage", t.TempDir()}, io.Discard, &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "only this process can send to it") || !strings.Contains(log.String(), "stopped") {
		t.Errorf("log %s", log.String())
	}
}

func TestWorkerNeedsBothEndpoints(t *testing.T) {
	for _, flag := range []string{"-moto-endpoint", "-dynamodb-endpoint"} {
		if err := run(t.Context(), []string{flag + "=http://127.0.0.1:1"}, io.Discard, io.Discard); !errors.Is(err, errNoStorage) {
			t.Errorf("%s: %v", flag, err)
		}
	}
}

func TestLabFlags(t *testing.T) {
	live := []string{"-aws", "-account=123456789012", "-region=us-east-1", "-run=1234567890abcdef"}
	parseArgs := func(args []string) (config, error) { return parse(args, io.Discard) }
	if c, err := parseArgs(live); err != nil || !c.target.Live {
		t.Fatal("complete target", err)
	}
	for _, args := range [][]string{live[1:], live[:3], {"-aws"}, {"-run="}, append(live, "-test-storage=x"), append(live, "-moto-endpoint="), append(live, "-dynamodb-endpoint=http://127.0.0.1:1234")} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

// resender only knows how to resend.
type resender struct {
	store.Queue
	n   int
	err error
}

func (r resender) Resend(context.Context, int) (int, error) { return r.n, r.err }

func TestResendSaysHowMany(t *testing.T) {
	failed := errors.New("the service stopped")
	for _, tt := range []struct {
		queue resender
		want  string
	}{
		{resender{}, "0 messages back in the queue\n"},
		{resender{n: 3}, "3 messages back in the queue\n"},
		{resender{n: 5}, "5 messages back in the queue. There may be more: run it again\n"},
		{resender{n: 2, err: failed}, "2 messages back in the queue\n"},
	} {
		var out bytes.Buffer
		if err := resend(t.Context(), tt.queue, 5, &out); !errors.Is(err, tt.queue.err) || out.String() != tt.want {
			t.Errorf("got %q and error %v, want %q and %v", out.String(), err, tt.want, tt.queue.err)
		}
	}
	if err := run(t.Context(), []string{"-resend-dead=1"}, io.Discard, io.Discard); !errors.Is(err, errNoStorage) {
		t.Errorf("without storage: %v", err)
	}
}

func TestStoredFleet(t *testing.T) {
	s := memory.NewFindings(time.Now)
	seen := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	f := finding.Finding{Rule: finding.RuleRegexHot, Service: "a", Function: "m.F", Fingerprint: "f1", Resource: finding.ResourceCPU, Share: 0.5, Cores: 1}
	if _, err := s.Record(t.Context(), store.Collected{ID: "1", Service: "a", CollectedAt: seen}, []finding.Finding{f}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveChecks(t.Context(), store.Collected{ID: "2", Service: "a", CollectedAt: seen.Add(time.Hour)}, []finding.RuleID{f.Rule}); err != nil {
		t.Fatal(err)
	}
	report, err := storedFleet(t.Context(), s, seen.Add(time.Hour))
	if err != nil || len(report.Fixed) != 1 || len(report.SameCode) != 0 {
		t.Fatalf("report %+v, error %v", report, err)
	}
	for format, want := range map[string]string{"text": "Fixed: ", "json": `"last_checked": "2026-01-02T01:00:00Z"`} {
		var out bytes.Buffer
		if err := printReport(report, format, &out); err != nil || !strings.Contains(out.String(), want) {
			t.Errorf("%s: error %v\n%s", format, err, out.String())
		}
	}
	if err := run(t.Context(), []string{"-report"}, io.Discard, io.Discard); !errors.Is(err, errNoStorage) {
		t.Errorf("without storage: %v", err)
	}
}
