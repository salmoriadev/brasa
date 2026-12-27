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
func All() []Rule { return []Rule{RegexHot{}, ConcatLoop{}, GCPressure{}} }

// DefaultThresholds returns PROVISIONAL limits. They were chosen by hand and
// not measured. Issue 6 calibrates them with the healthy and the defective
// example services.
func DefaultThresholds() Thresholds {
	return Thresholds{
		MinSamples:  200,
		RegexShare:  0.05,
		ConcatShare: 0.05,
		GCShare:     0.25,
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
