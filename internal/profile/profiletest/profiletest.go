// Package profiletest builds small pprof profiles for tests.
package profiletest

import (
	"fmt"
	"strconv"
	"strings"

	pprof "github.com/google/pprof/profile"
)

// Sample is one stack. Each frame is "function", "function@file" or
// "function@file:line", leaf first. The file may contain "@".
type Sample struct {
	Count int64
	// Bytes is the total size allocated; ignored in CPU profiles.
	Bytes int64
	Stack []string
}

// S is a shorter way to write a CPU sample.
func S(count int64, stack ...string) Sample { return Sample{Count: count, Stack: stack} }

// CPU returns a profile sampled at 100 Hz, as the Go runtime does.
func CPU(samples ...Sample) *pprof.Profile {
	const period = 10_000_000
	b := newBuilder(period, unit("cpu", "nanoseconds"), unit("samples", "count"), unit("cpu", "nanoseconds"))
	for _, s := range samples {
		b.add(s.Stack, s.Count, s.Count*period)
	}
	return b.p
}

// Heap returns an allocation profile in which every allocation was sampled.
func Heap(samples ...Sample) *pprof.Profile {
	b := newBuilder(1, unit("space", "bytes"), unit("alloc_objects", "count"), unit("alloc_space", "bytes"),
		unit("inuse_objects", "count"), unit("inuse_space", "bytes"))
	for _, s := range samples {
		b.add(s.Stack, s.Count, s.Bytes, 0, 0)
	}
	return b.p
}

type builder struct {
	p         *pprof.Profile
	functions map[[2]string]*pprof.Function
}

func unit(name, unit string) *pprof.ValueType { return &pprof.ValueType{Type: name, Unit: unit} }

func newBuilder(period int64, periodType *pprof.ValueType, types ...*pprof.ValueType) *builder {
	return &builder{
		p:         &pprof.Profile{Period: period, PeriodType: periodType, SampleType: types},
		functions: map[[2]string]*pprof.Function{},
	}
}

func (b *builder) add(stack []string, values ...int64) {
	sample := &pprof.Sample{Value: values}
	for _, frame := range stack {
		name, position, _ := strings.Cut(frame, "@")
		file, line := position, int64(0)
		if i := strings.LastIndexByte(position, ':'); i >= 0 {
			n, err := strconv.ParseInt(position[i+1:], 10, 64)
			if err != nil {
				panic(fmt.Sprintf("profiletest: bad line in %q", frame))
			}
			file, line = position[:i], n
		}
		fn := b.functions[[2]string{name, file}]
		if fn == nil {
			fn = &pprof.Function{ID: uint64(len(b.p.Function) + 1), Name: name, SystemName: name, Filename: file}
			b.functions[[2]string{name, file}] = fn
			b.p.Function = append(b.p.Function, fn)
		}
		loc := &pprof.Location{ID: uint64(len(b.p.Location) + 1), Line: []pprof.Line{{Function: fn, Line: line}}}
		b.p.Location = append(b.p.Location, loc)
		sample.Location = append(sample.Location, loc)
	}
	b.p.Sample = append(b.p.Sample, sample)
}
