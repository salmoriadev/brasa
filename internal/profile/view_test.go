package profile

import (
	"errors"
	"math"
	"testing"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/profile/profiletest"
)

func contains(name string) func(Sample) string {
	return func(s Sample) string {
		for _, f := range s.Stack {
			if f.Function == name {
				return name
			}
		}
		return ""
	}
}

func TestRecursionDoesNotInflateShares(t *testing.T) {
	v, err := CPU(profiletest.CPU(
		profiletest.S(25, "main.walk", "main.walk", "main.walk", "main.main"),
		profiletest.S(75, "main.other", "main.main"),
	))
	if err != nil {
		t.Fatal(err)
	}
	got := v.Group(contains("main.walk"))["main.walk"]
	if got.Fraction != 0.25 || got.Count != 25 {
		t.Errorf("share = %+v, want 0.25 of 25 samples", got)
	}
}

func TestSampleTypeIsChosenByName(t *testing.T) {
	p := profiletest.CPU(profiletest.S(2, "main.main"))
	p.SampleType[0], p.SampleType[1] = p.SampleType[1], p.SampleType[0]
	p.Sample[0].Value = []int64{20, 2}
	v, err := CPU(p)
	if err != nil {
		t.Fatal(err)
	}
	if v.Weight != 20 || v.Count != 2 {
		t.Errorf("weight = %v, count = %v; want 20 and 2", v.Weight, v.Count)
	}
}

func TestMissingSampleType(t *testing.T) {
	if _, err := CPU(profiletest.Heap()); !errors.Is(err, ErrNoSampleType) {
		t.Errorf("CPU of a heap profile: error = %v", err)
	}
	if _, err := Alloc(profiletest.CPU()); !errors.Is(err, ErrNoSampleType) {
		t.Errorf("Alloc of a CPU profile: error = %v", err)
	}
	if _, err := CPU(nil); !errors.Is(err, ErrNoSampleType) {
		t.Errorf("CPU of nil: error = %v", err)
	}
}

func TestViewSkipsUnusableSamples(t *testing.T) {
	p := profiletest.CPU(profiletest.S(-5, "main.a"), profiletest.S(0, "main.b"), profiletest.S(1, "main.c"))
	p.Sample = append(p.Sample, nil, &pprof.Sample{Value: []int64{1}})
	v, err := CPU(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Samples) != 1 || v.Count != 1 {
		t.Errorf("view = %+v, want only main.c", v)
	}
}

func TestAllocCountUndoesSampling(t *testing.T) {
	// 10 sampled objects of 1 KiB at the default rate, scaled as the runtime does.
	const rate, size, sampled = 512 << 10, 1 << 10, 10
	objects := int64(sampled / (1 - math.Exp(-float64(size)/rate)))
	p := profiletest.Heap(profiletest.Sample{Count: objects, Bytes: objects * size, Stack: []string{"main.f"}})
	p.Period = rate
	v, err := Alloc(p)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(v.Count-sampled) > 0.01 {
		t.Errorf("count = %v, want about %d", v.Count, sampled)
	}
}
