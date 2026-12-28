package analyze

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/rules"
	"github.com/salmoriadev/brasa/internal/store"
)

const examplesModule = "github.com/salmoriadev/brasa/examples/"

var (
	realProfiles = filepath.Join("..", "..", "testdata", "profiles")
	realServices = []string{"address-intake", "invoice-export", "product-search", "shipping-quote"}
)

func sourceOf(service string) string { return filepath.Join("..", "..", "examples", service) }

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

func TestRealProfilesThroughTheQueue(t *testing.T) {
	var sources []string
	for _, service := range realServices {
		sources = append(sources, sourceOf(service))
	}
	opened, err := OpenSources(sources)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = opened.Close() }()
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t)
		for _, service := range realServices {
			m := store.Collected{ID: service, Service: service, Module: examplesModule + service, Replicas: 2, CollectedAt: collected}
			for kind, id := range map[string]*store.ProfileID{"cpu": &m.CPU, "heap": &m.Heap} {
				data, err := os.ReadFile(filepath.Join(realProfiles, service, kind+".pb.gz"))
				if err != nil {
					t.Fatal(err)
				}
				if *id, err = e.profiles.Put(t.Context(), data); err != nil {
					t.Fatal(err)
				}
			}
			e.send(t, m, m)
		}
		w := e.worker()
		w.Sources, w.concurrency = opened, 3
		runFor(t, w, time.Hour)
		if dead := e.dead(t); len(dead) != 0 {
			t.Errorf("dead letters %v", dead)
		}
		checkReal(t, fleet.New(e.records(t)))
	})
}

func TestSourceStaysInside(t *testing.T) {
	outside := t.TempDir()
	dir := t.TempDir()
	for path, data := range map[string]string{
		filepath.Join(outside, "secret.go"): "package secret",
		filepath.Join(dir, "go.mod"):        "// a comment\nmodule \"example.com/a\" // another\n",
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSources([]string{dir})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	source := s.Source("example.com/a")
	if source == nil {
		t.Fatal("no source")
	}
	if _, err := source.Open("link/secret.go"); err == nil {
		t.Error("the link was followed")
	}
	for _, module := range []string{"", "example.com", "example.com/b"} {
		if s.Source(module) != nil {
			t.Errorf("module %q got a source", module)
		}
	}
	// The rules must see no source at all, and not a source that is empty.
	in := rules.Input{Service: "s", Source: s.Source("")}
	if o := (rules.ConcatLoop{}).Evaluate(in, rules.DefaultThresholds()); o.Status != rules.StatusInsufficientData {
		t.Errorf("status %s", o.Status)
	}
}
