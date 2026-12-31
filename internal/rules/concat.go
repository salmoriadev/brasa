package rules

import (
	"fmt"
	"slices"
	"strings"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
)

// ConcatLoop reports functions that accumulate strings by concatenation in a loop.
type ConcatLoop struct{}

// ID implements Rule.
func (ConcatLoop) ID() finding.RuleID { return finding.RuleConcatLoop }

// concatName stands for the whole family in the excerpt. The compiler picks
// concatstring2, concatstring3 and so on by the number of operands.
const concatName = "runtime.concatstrings"

// Evaluate implements Rule.
//
// The two profiles give different evidence. A CPU profile shows
// runtime.concatstring* right below the function. A heap profile does not: the
// runtime removes its own frames from the leaf, so all that is left is the
// function and the line that allocated. There, the line must be the line of a
// string concatenation in the source.
//
// The same code gets the same fingerprint from both. When both reach the
// threshold, the CPU finding is reported, because the fleet is ranked by CPU.
func (r ConcatLoop) Evaluate(in Input, limits Thresholds) Outcome {
	if in.Source == nil {
		return insufficient(r.ID(), "the source is needed to confirm the loop")
	}
	cpu, cpuErr := load(in.CPU, profile.CPU, limits)
	heap, heapErr := load(in.Heap, profile.Alloc, limits)
	if cpuErr != nil && heapErr != nil {
		return insufficient(r.ID(), "CPU profile: %v; heap profile: %v", cpuErr, heapErr)
	}

	source := newSourceTree(in.Source, moduleOf(in))
	var found, unconfirmed []finding.Finding
	add := func(v profile.View, resource finding.Resource) {
		classify := func(want verdict) func(profile.Sample) (finding.Finding, bool) {
			return func(s profile.Sample) (finding.Finding, bool) {
				frame, proven, ok := concatCaller(s.Stack, source.module, resource)
				if !ok {
					return finding.Finding{}, false
				}
				got, file := source.check(frame, proven)
				// Every function that allocates gets here. Not having the source
				// of one of them says nothing about concatenation.
				if got != want || got == notFound && !proven {
					return finding.Finding{}, false
				}
				return finding.Finding{
					Rule:     r.ID(),
					Service:  in.Service,
					Module:   finding.OwnerModule(frame, source.module),
					Function: frame.Function,
					File:     file,
					Line:     frame.Line,
					Stack:    []string{concatName, frame.Function},
				}, true
			}
		}
		for _, f := range collect(v, resource, limits.ConcatShare, classify(accumulating)) {
			if !slices.ContainsFunc(found, func(o finding.Finding) bool { return o.Fingerprint == f.Fingerprint }) {
				found = append(found, f)
			}
		}
		unconfirmed = append(unconfirmed, collect(v, resource, limits.ConcatShare, classify(notFound))...)
	}
	var detail []string
	if cpuErr == nil {
		add(cpu, finding.ResourceCPU)
	} else {
		detail = append(detail, fmt.Sprintf("CPU profile not used: %v", cpuErr))
	}
	if heapErr == nil {
		add(heap, finding.ResourceAlloc)
	} else {
		detail = append(detail, fmt.Sprintf("heap profile not used: %v", heapErr))
	}
	if len(unconfirmed) > 0 {
		detail = append(detail, "source not found for "+unconfirmed[0].Function)
	}

	out := Outcome{Rule: r.ID(), Status: StatusClean, Findings: found, Detail: strings.Join(detail, "; "), Partial: len(detail) > 0}
	switch {
	case len(found) > 0:
		out.Status = StatusFound
	case len(unconfirmed) > 0:
		out.Status = StatusInsufficientData
	}
	return out
}

// concatCaller returns the function that may have concatenated strings, and
// whether the stack proves that it did. In a heap profile the proof is usually
// missing, and the function that allocated is the candidate.
//
// Only the direct caller counts. When the standard library concatenates, the
// loop, if any, is not in the code of the service.
func concatCaller(stack []profile.Frame, module string, resource finding.Resource) (caller profile.Frame, proven, ok bool) {
	i := slices.IndexFunc(stack, concatenates)
	proven = i >= 0
	switch {
	case proven:
		for i < len(stack) && concatenates(stack[i]) {
			i++
		}
	case resource == finding.ResourceAlloc:
		i = 0
	default:
		return caller, false, false
	}
	if i >= len(stack) || stack[i].Standard(module) {
		return caller, proven, false
	}
	return stack[i], proven, true
}

func concatenates(f profile.Frame) bool {
	return f.Package == "runtime" && strings.HasPrefix(f.Symbol, "concatstring")
}
