package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/analyze"
	"github.com/salmoriadev/brasa/internal/fleet"
	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

const (
	metadataBytes = 64 << 10
	reportLimit   = 10_000 // findings per state
)

// analyzeDirectory analyzes a directory with one subdirectory per service, each
// with cpu.pb.gz, heap.pb.gz or both, and returns the report of that fleet. It
// needs no queue and keeps nothing. modules has the module path of the services
// where it is known.
//
// A service that cannot be read is in the report as undecided, and in failures. It
// does not stop the others, unlike err, which comes without a report.
func analyzeDirectory(ctx context.Context, a analyze.Analyzer, dir string, modules map[string]string) (report fleet.Report, failures []error, err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fleet.Report{}, nil, err
	}
	defer func() { _ = root.Close() }()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return fleet.Report{}, nil, err
	}

	findings := memory.NewFindings(time.Now)
	var undecided []fleet.Undecided
	services := map[string]bool{}
	for _, entry := range entries {
		service := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(service, ".") {
			continue
		}
		services[service] = true
		found, err := analyzeService(ctx, a, root, service, modules[service], findings)
		if ctx.Err() != nil {
			return fleet.Report{}, nil, ctx.Err()
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("service %q: %w", service, err))
			found = []fleet.Undecided{{Service: service, Detail: err.Error()}}
		}
		undecided = append(undecided, found...)
	}
	if len(services) == 0 {
		return fleet.Report{}, nil, fmt.Errorf("%q has no directory of a service", dir)
	}
	for service := range modules {
		if !services[service] {
			return fleet.Report{}, nil, fmt.Errorf("-module names the service %q, which is not in %q", service, dir)
		}
	}

	records, truncated, err := fleet.Load(ctx, findings, reportLimit)
	if err != nil {
		return fleet.Report{}, nil, err
	}
	report = fleet.New(records)
	report.Truncated = truncated
	report.Undecided = append(report.Undecided, undecided...)
	return report, failures, nil
}

func analyzeService(ctx context.Context, a analyze.Analyzer, root *os.Root, service, module string, findings store.Findings) ([]fleet.Undecided, error) {
	cpu, cpuTime, err := readProfile(root, service+"/cpu.pb.gz")
	if err != nil {
		return nil, err
	}
	heap, heapTime, err := readProfile(root, service+"/heap.pb.gz")
	if err != nil {
		return nil, err
	}
	if cpu == nil && heap == nil {
		return nil, errors.New("no cpu.pb.gz and no heap.pb.gz")
	}
	m := store.Collected{ID: service, Service: service, Module: module}
	if m.CollectedAt, err = collectedAt(root, service+"/metadata.json"); err != nil {
		return nil, err
	}
	if m.CollectedAt.IsZero() {
		m.CollectedAt = cpuTime
		if heapTime.After(cpuTime) {
			m.CollectedAt = heapTime
		}
	}
	outcomes, err := a.Evaluate(ctx, m, cpu, heap)
	if err != nil {
		return nil, err
	}
	if _, err := findings.Record(ctx, m, analyze.FindingsOf(outcomes)); err != nil {
		return nil, err
	}
	return fleet.FromOutcomes(service, outcomes), nil
}

// readProfile returns nil when the file does not exist, and otherwise also the
// time the file was changed.
func readProfile(root *os.Root, name string) (*pprof.Profile, time.Time, error) {
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	p, err := profile.Read(f, profile.DefaultLimits())
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("%s: %w", name, err)
	}
	return p, info.ModTime(), nil
}

// collectedAt reads the time of the collection from the optional metadata. It is
// zero when unknown.
func collectedAt(root *os.Root, name string) (time.Time, error) {
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = f.Close() }()
	var metadata struct {
		CollectedAt time.Time `json:"collected_at"`
	}
	if err := json.NewDecoder(io.LimitReader(f, metadataBytes)).Decode(&metadata); err != nil {
		return time.Time{}, fmt.Errorf("%s: %w", name, err)
	}
	return metadata.CollectedAt, nil
}
