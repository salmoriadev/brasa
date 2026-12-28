package rules

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
)

// All returns every rule, in the order they are reported.
//
// CPUThrottled is not here, because it needs a measurement that a profile does
// not have. See WithThrottling.
func All() []Rule { return []Rule{RegexHot{}, ConcatLoop{}, GCPressure{}} }

// WithThrottling returns the rules for whoever also has Input.Throttling, such
// as the analyzer of the fleet.
func WithThrottling() []Rule { return append(All(), CPUThrottled{}) }

// DefaultThresholds returns limits calibrated on 2026-12-27 with the four example
// services, from the profiles in testdata/profiles. Observed shares:
//
//	                address-intake  invoice-export  product-search  shipping-quote (healthy)
//	regex-hot, CPU       22.6%            0               0               0
//	concat-loop, CPU      0              33.0%            0               0
//	concat-loop, alloc    0              99.5%            0               0
//	gc-pressure, CPU     17.4%           31.3%           25.1%            3.0%
//
// GCShare is 10%: 3.3 times the healthy service and 1.7 times below the lowest
// real symptom. RegexShare and ConcatShare are 5%, at least 4.5 times below the
// defects. Nothing was seen between 0 and them, so their margin above healthy
// code is a judgment: a rare compilation or concatenation is not worth a patch.
// MinSamples is 200, where a 5% share is still 10 samples; the smallest CPU
// profile has 678.
//
// This is a small basis: four services written for this purpose, one collection
// each, on macOS and on a busy machine. System calls and thread signals weigh
// more there than in a Linux container, so shares will be different in one.
//
// The limits of cpu-throttled are not calibrated. ThrottledShare is 25%, the
// default of the CPUThrottlingHigh alert of
// https://github.com/kubernetes-monitoring/kubernetes-mixin. MinPeriods is 100,
// where one throttled period weighs 1%. With the usual period of 100 ms, it is
// 10 s in which the container had something to run.
func DefaultThresholds() Thresholds {
	return Thresholds{
		MinSamples:  200,
		RegexShare:  0.05,
		ConcatShare: 0.05,
		GCShare:     0.10,

		MinPeriods:     100,
		ThrottledShare: 0.25,
	}
}

// load builds a view of a profile and refuses it when it has too few samples.
// The limit applies to the whole profile, not to the samples of one finding.
func load(p *pprof.Profile, view func(*pprof.Profile) (profile.View, error), limits Thresholds) (profile.View, error) {
	if p == nil {
		return profile.View{}, errors.New("not collected")
	}
	v, err := view(p)
	if err != nil {
		return v, err
	}
	if len(v.Samples) == 0 || v.Count < float64(limits.MinSamples) {
		return v, fmt.Errorf("too few samples: %.0f, need %d", v.Count, limits.MinSamples)
	}
	return v, nil
}

func insufficient(rule finding.RuleID, format string, args ...any) Outcome {
	return Outcome{Rule: rule, Status: StatusInsufficientData, Detail: fmt.Sprintf(format, args...)}
}

type position struct {
	file string
	line int64
}

// collect groups the samples that classify accepts and returns the groups that
// reach the threshold, largest first. classify fills everything that depends
// on the stack alone. Samples with the same fingerprint form one finding, whose
// position is the one that weighs the most.
func collect(v profile.View, resource finding.Resource, threshold float64,
	classify func(profile.Sample) (finding.Finding, bool),
) []finding.Finding {
	found := map[string]finding.Finding{}
	positions := map[string]map[position]float64{}
	shares := v.Group(func(s profile.Sample) string {
		f, ok := classify(s)
		if !ok {
			return ""
		}
		key := finding.Fingerprint(f)
		if positions[key] == nil {
			positions[key] = map[position]float64{}
		}
		positions[key][position{f.File, f.Line}] += s.Weight
		found[key] = f
		return key
	})
	var out []finding.Finding
	for key, share := range shares {
		if share.Fraction < threshold {
			continue
		}
		f := found[key]
		p := heaviest(positions[key])
		f.File, f.Line = p.file, p.line
		f.Fingerprint, f.Resource = key, resource
		f.Share, f.Samples = share.Fraction, int64(math.Round(share.Count))
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b finding.Finding) int {
		return cmp.Or(cmp.Compare(b.Share, a.Share), cmp.Compare(a.Fingerprint, b.Fingerprint))
	})
	return out
}

func heaviest(weights map[position]float64) position {
	var best position
	first := true
	for p, w := range weights {
		order := cmp.Or(cmp.Compare(w, weights[best]), cmp.Compare(best.file, p.file), cmp.Compare(best.line, p.line))
		if first || order > 0 {
			best, first = p, false
		}
	}
	return best
}

// moduleOf returns the module of the service, read from the source when the
// caller does not know it.
func moduleOf(in Input) string {
	if in.Module != "" || in.Source == nil {
		return in.Module
	}
	data, err := fs.ReadFile(in.Source, "go.mod")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "//")
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "module" {
			return strings.Trim(fields[1], "\"`")
		}
	}
	return ""
}

// sourceFile finds, in the source of the service, the file a frame was
// compiled from. The path is relative to the module root.
func sourceFile(source fs.FS, module string, f profile.Frame) (string, bool) {
	if source == nil || f.File == "" || finding.OwnerModule(f, module) != module {
		return "", false
	}
	exists := func(name string) bool {
		if !fs.ValidPath(name) {
			return false
		}
		info, err := fs.Stat(source, name)
		return err == nil && info.Mode().IsRegular()
	}
	if f.Package != "main" {
		if module == "" {
			return "", false
		}
		// The import path says which directory it is.
		dir := strings.TrimPrefix(strings.TrimPrefix(f.Package, module), "/")
		name := path.Join(dir, path.Base(f.File))
		return name, exists(name)
	}
	// Package main hides its directory. The recorded path is the module root,
	// or the module path under -trimpath, followed by what we want. The longest
	// tail that exists is the most specific one.
	name := strings.TrimPrefix(f.File, "/")
	if rest, ok := strings.CutPrefix(name, module+"/"); ok && module != "" {
		return rest, exists(rest)
	}
	for {
		if exists(name) {
			return name, true
		}
		_, rest, ok := strings.Cut(name, "/")
		if !ok {
			return "", false
		}
		name = rest
	}
}
