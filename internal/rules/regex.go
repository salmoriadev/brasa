package rules

import (
	"fmt"
	"slices"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
)

// RegexHot reports functions that spend CPU compiling regular expressions
// after the program has started.
type RegexHot struct{}

// ID implements Rule.
func (RegexHot) ID() finding.RuleID { return finding.RuleRegexHot }

// Evaluate implements Rule.
//
// Each way of reaching the compilation is a finding of its own, with its own
// share: a function that calls both regexp.MustCompile and regexp.MatchString
// has two things to fix.
func (r RegexHot) Evaluate(in Input, limits Thresholds) Outcome {
	v, err := load(in.CPU, profile.CPU, limits)
	if err != nil {
		return insufficient(r.ID(), "CPU profile: %v", err)
	}
	module := moduleOf(in)
	found := collect(v, finding.ResourceCPU, limits.RegexShare, func(s profile.Sample) (finding.Finding, bool) {
		from := slices.IndexFunc(s.Stack, compilesRegex)
		if from < 0 || slices.ContainsFunc(s.Stack[from:], runsOnce) {
			return finding.Finding{}, false
		}
		function := finding.Attribute(s.Stack[from:], module)
		if function < 0 {
			return finding.Finding{}, false
		}
		function += from
		// MustCompile calls Compile. Start at the one that was really called.
		for i := from; i < function; i++ {
			if compilesRegex(s.Stack[i]) {
				from = i
			}
		}
		frame := s.Stack[function]
		f := finding.Finding{
			Rule:     r.ID(),
			Service:  in.Service,
			Module:   finding.OwnerModule(frame, module),
			Function: frame.Function,
			File:     frame.File,
			Line:     frame.Line,
			Stack:    finding.Excerpt(s.Stack[from : function+1]),
		}
		if name, ok := sourceFile(in.Source, module, frame); ok {
			f.File = name
		}
		return f, true
	})
	if len(found) == 0 {
		return Outcome{Rule: r.ID(), Status: StatusClean}
	}
	return Outcome{
		Rule: r.ID(), Status: StatusFound, Findings: found,
		Detail: fmt.Sprintf("%d call path(s) compile regular expressions while running", len(found)),
	}
}

func compilesRegex(f profile.Frame) bool {
	if f.Package != "regexp" {
		return false
	}
	switch f.Symbol {
	case "Compile", "MustCompile", "CompilePOSIX", "MustCompilePOSIX":
		return true
	}
	return false
}

// runsOnce recognizes package initialization and the helpers of package sync
// that call a function a single time.
func runsOnce(f profile.Frame) bool {
	if f.Initializer() {
		return true
	}
	if f.Package != "sync" {
		return false
	}
	switch f.Symbol {
	case "(*Once).Do", "(*Once).doSlow", "OnceFunc", "OnceValue", "OnceValues":
		return true
	}
	return false
}
