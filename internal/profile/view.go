package profile

import (
	"errors"
	"fmt"
	"math"

	pprof "github.com/google/pprof/profile"
)

// ErrNoSampleType means the profile does not measure what was asked for.
var ErrNoSampleType = errors.New("profile does not have the sample type")

// Sample is one stack with what it weighs.
type Sample struct {
	// Stack is leaf first and never changed after View is built.
	Stack []Frame
	// Weight is in the unit of the view: nanoseconds or bytes.
	Weight float64
	// Count is how many times the profiler observed the stack.
	Count float64
}

// View is a profile reduced to one resource.
type View struct {
	Samples []Sample
	Weight  float64
	Count   float64
}

// Share is the part of a view that belongs to one group.
type Share struct {
	// Fraction goes from 0 to 1.
	Fraction float64
	Count    float64
}

// SampleIndex returns the position of a sample type, such as "cpu", "samples"
// or "alloc_space", in the values of each sample.
func SampleIndex(p *pprof.Profile, name string) (int, error) {
	if p != nil {
		for i, t := range p.SampleType {
			if t != nil && t.Type == name {
				return i, nil
			}
		}
	}
	return 0, fmt.Errorf("%w %q", ErrNoSampleType, name)
}

// CPU views a CPU profile. Shares are of the CPU time that was sampled, not of
// the CPU the service was allowed to use.
func CPU(p *pprof.Profile) (View, error) {
	weight, err := SampleIndex(p, "cpu")
	if err != nil {
		return View{}, err
	}
	count, err := SampleIndex(p, "samples")
	if err != nil {
		return View{}, err
	}
	return newView(p, weight, count, func(_, count float64) float64 { return count }), nil
}

// Alloc views the bytes allocated since the process started, freed or not.
//
// The profile holds estimates of all allocations, scaled up from the ones that
// were sampled. Count undoes that scaling, so that a few samples are not taken
// for strong evidence.
func Alloc(p *pprof.Profile) (View, error) {
	space, err := SampleIndex(p, "alloc_space")
	if err != nil {
		return View{}, err
	}
	objects, err := SampleIndex(p, "alloc_objects")
	if err != nil {
		return View{}, err
	}
	rate := float64(p.Period)
	return newView(p, space, objects, func(bytes, objects float64) float64 {
		if rate <= 1 {
			return objects
		}
		// Inverse of scaleHeapSample in runtime/pprof.
		return objects * (1 - math.Exp(-bytes/objects/rate))
	}), nil
}

func newView(p *pprof.Profile, weight, count int, observed func(weight, count float64) float64) View {
	var v View
	names := map[*pprof.Function]Frame{}
	for _, s := range p.Sample {
		if s == nil || weight >= len(s.Value) || count >= len(s.Value) {
			continue
		}
		// Collected profiles have no negative values, only differences of two
		// profiles do. Zeros carry no
		// evidence.
		if s.Value[weight] <= 0 || s.Value[count] <= 0 {
			continue
		}
		sample := Sample{Stack: stackOf(s, names), Weight: float64(s.Value[weight])}
		sample.Count = observed(sample.Weight, float64(s.Value[count]))
		v.Samples = append(v.Samples, sample)
		v.Weight += sample.Weight
		v.Count += sample.Count
	}
	return v
}

// Group adds up samples by key. A sample belongs to one group at most, so a
// function that appears many times in a stack still counts once. An empty key
// leaves the sample out of every group, but not out of the total.
func (v View) Group(key func(Sample) string) map[string]Share {
	groups := map[string]Share{}
	for _, s := range v.Samples {
		k := key(s)
		if k == "" {
			continue
		}
		g := groups[k]
		g.Fraction += s.Weight
		g.Count += s.Count
		groups[k] = g
	}
	for k, g := range groups {
		// Rounding may leave the sum slightly above the total.
		g.Fraction = min(g.Fraction/v.Weight, 1)
		groups[k] = g
	}
	return groups
}
