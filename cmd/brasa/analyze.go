package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/profile"
	"github.com/salmoriadev/brasa/internal/rules"
)

// analyzeOptions is the command line of "brasa analyze".
type analyzeOptions struct {
	cpu, heap       string
	service, module string
	source          string
	format          string
	limits          rules.Thresholds
}

// analysis is the JSON output. Its fields are always present.
type analysis struct {
	Service string `json:"service"`
	// Module is empty when unknown.
	Module     string           `json:"module"`
	Thresholds rules.Thresholds `json:"thresholds"`
	// Rules has every rule, in a fixed order. Their findings are not repeated
	// here: all of them are in Findings.
	Rules []rules.Outcome `json:"rules"`
	// Findings has the findings of every rule, largest share first.
	Findings []finding.Finding `json:"findings"`
}

// runAnalyze applies every rule to the profiles of one service. Findings are a
// result and not an error, and so is insufficient data.
func runAnalyze(ctx context.Context, args []string, stdout, _ io.Writer) error {
	opts, err := parseAnalyze(args, stdout)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	report, err := analyze(ctx, opts)
	if err != nil {
		return err
	}
	var out []byte
	if opts.format == "json" {
		if out, err = analysisJSON(report); err != nil {
			return err
		}
	} else {
		out = analysisText(report)
	}
	if _, err := stdout.Write(out); err != nil {
		return fmt.Errorf("write the result: %w", err)
	}
	return nil
}

// parseAnalyze returns errUsage for a wrong command line, and flag.ErrHelp
// after writing the help that was asked for.
func parseAnalyze(args []string, stdout io.Writer) (analyzeOptions, error) {
	opts := analyzeOptions{limits: rules.DefaultThresholds()}
	flags := flag.NewFlagSet("analyze", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // run reports the error, once
	flags.StringVar(&opts.cpu, "cpu", "", "CPU profile, a pprof `file`")
	flags.StringVar(&opts.heap, "heap", "", "heap profile, a pprof `file`")
	flags.StringVar(&opts.service, "service", "", "`name` of the service (required)")
	flags.StringVar(&opts.module, "module", "", "module `path` of the service (default: read from go.mod in -source)")
	flags.StringVar(&opts.source, "source", "", "module root of the service, a `directory`; concat-loop needs it")
	flags.StringVar(&opts.format, "format", "text", "output `format`: text or json")
	flags.Int64Var(&opts.limits.MinSamples, "min-samples", opts.limits.MinSamples, "samples a profile needs to be used, at least 1")
	flags.Float64Var(&opts.limits.RegexShare, "regex-share", opts.limits.RegexShare, "smallest `share` reported by regex-hot, from 0 to 1")
	flags.Float64Var(&opts.limits.ConcatShare, "concat-share", opts.limits.ConcatShare, "smallest `share` reported by concat-loop, from 0 to 1")
	flags.Float64Var(&opts.limits.GCShare, "gc-share", opts.limits.GCShare, "smallest `share` reported by gc-pressure, from 0 to 1")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, _ = fmt.Fprintln(stdout, "usage: brasa analyze -service name [-cpu file] [-heap file] [flags]")
			flags.SetOutput(stdout)
			flags.PrintDefaults()
			return opts, err
		}
		return opts, fmt.Errorf("%w: %w", errUsage, err)
	}
	if flags.NArg() > 0 {
		return opts, fmt.Errorf("%w: unexpected argument %q", errUsage, flags.Arg(0))
	}
	if opts.cpu == "" && opts.heap == "" {
		return opts, fmt.Errorf("%w: at least one of -cpu and -heap is required", errUsage)
	}
	// Without it, process-level findings of different services would have the
	// same fingerprint.
	if opts.service == "" {
		return opts, fmt.Errorf("%w: -service is required", errUsage)
	}
	if opts.format != "text" && opts.format != "json" {
		return opts, fmt.Errorf("%w: unknown format %q, want text or json", errUsage, opts.format)
	}
	if opts.limits.MinSamples < 1 {
		return opts, fmt.Errorf("%w: -min-samples must be at least 1, got %d", errUsage, opts.limits.MinSamples)
	}
	for _, share := range []struct {
		name  string
		value float64
	}{
		{"regex-share", opts.limits.RegexShare},
		{"concat-share", opts.limits.ConcatShare},
		{"gc-share", opts.limits.GCShare},
	} {
		// Written so that NaN, which fails every comparison, is refused.
		if !(share.value >= 0 && share.value <= 1) {
			return opts, fmt.Errorf("%w: -%s must be from 0 to 1, got %v", errUsage, share.name, share.value)
		}
	}
	return opts, nil
}

func analyze(ctx context.Context, opts analyzeOptions) (analysis, error) {
	in := rules.Input{Service: opts.service, Module: opts.module}
	for _, p := range []struct {
		kind, path string
		into       **pprof.Profile
	}{
		{"CPU", opts.cpu, &in.CPU},
		{"heap", opts.heap, &in.Heap},
	} {
		if p.path == "" {
			continue
		}
		read, err := profile.ReadFile(p.path, profile.DefaultLimits())
		if err != nil {
			return analysis{}, fmt.Errorf("%s profile %q: %w", p.kind, p.path, err)
		}
		*p.into = read
	}
	if opts.source != "" {
		// A root, unlike os.DirFS, does not follow links that leave it.
		root, err := os.OpenRoot(opts.source)
		if err != nil {
			return analysis{}, fmt.Errorf("open the source: %w", err)
		}
		defer func() { _ = root.Close() }()
		in.Source = root.FS()
		if in.Module == "" {
			if in.Module, err = readModule(in.Source); err != nil {
				return analysis{}, fmt.Errorf("find the module in %q, use -module to set it: %w", opts.source, err)
			}
		}
	}

	report := analysis{
		Service:    in.Service,
		Module:     in.Module,
		Thresholds: opts.limits,
		Rules:      []rules.Outcome{},
		Findings:   []finding.Finding{},
	}
	for _, rule := range rules.All() {
		if err := ctx.Err(); err != nil {
			return analysis{}, err
		}
		outcome := rule.Evaluate(in, opts.limits)
		report.Findings = append(report.Findings, outcome.Findings...)
		outcome.Findings = nil
		report.Rules = append(report.Rules, outcome)
	}
	slices.SortStableFunc(report.Findings, func(a, b finding.Finding) int {
		return cmp.Or(cmp.Compare(b.Share, a.Share), cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Fingerprint, b.Fingerprint))
	})
	return report, nil
}

// readModule returns the module path declared in go.mod.
func readModule(source fs.FS) (string, error) {
	data, err := fs.ReadFile(source, "go.mod")
	if err != nil {
		return "", err
	}
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "//")
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == "module" {
			if module := strings.Trim(fields[1], "\"`"); module != "" {
				return module, nil
			}
		}
	}
	return "", errors.New("go.mod has no module line")
}

func analysisJSON(report analysis) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return nil, fmt.Errorf("encode the result: %w", err)
	}
	// JSON allows some control characters as they are, such as U+009B, which
	// starts a terminal sequence. They can only be inside strings, where an
	// escape means the same.
	var out []byte
	for _, r := range buf.String() {
		switch {
		case r == '\n' || unicode.IsPrint(r):
			out = utf8.AppendRune(out, r)
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			out = fmt.Appendf(out, `\u%04x\u%04x`, high, low)
		default:
			out = fmt.Appendf(out, `\u%04x`, r)
		}
	}
	return out, nil
}

func analysisText(report analysis) []byte {
	var b bytes.Buffer
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }

	line("service  %s", printable(report.Service))
	line("module   %s", printable(cmp.Or(report.Module, "unknown")))
	line("")
	line("Rules")
	undecided := 0
	for _, r := range report.Rules {
		status := printable(string(r.Status))
		if r.Status == rules.StatusInsufficientData {
			status = "INSUFFICIENT DATA"
			undecided++
		}
		line("%s", strings.TrimRight(fmt.Sprintf("  %-12s  %-17s  %s", r.Rule, status, printable(r.Detail)), " "))
	}
	line("")
	if len(report.Findings) == 0 {
		line("No findings")
	} else {
		line("Findings, largest share first")
	}
	for i, f := range report.Findings {
		line("")
		line("  %d. %s: %.1f%% of %s, %d samples", i+1, f.Rule, 100*f.Share, resourceName(f.Resource), f.Samples)
		if f.Function == "" {
			line("     function     none, it belongs to the whole process")
		} else {
			line("     function     %s", printable(f.Function))
			line("     module       %s", printable(cmp.Or(f.Module, "unknown")))
		}
		if f.File != "" {
			line("     file         %s:%d", printable(f.File), f.Line)
		}
		if len(f.Stack) > 0 {
			line("     stack        %s", printable(strings.Join(f.Stack, " < ")))
		}
		line("     fingerprint  %s", f.Fingerprint)
	}
	if undecided > 0 {
		line("")
		line("%d of %d rules had insufficient data. This is not a clean result.", undecided, len(report.Rules))
	}
	return b.Bytes()
}

func resourceName(r finding.Resource) string {
	switch r {
	case finding.ResourceCPU:
		return "sampled CPU time"
	case finding.ResourceAlloc:
		return "allocated bytes"
	}
	return string(r)
}

// printable escapes what could control a terminal or disguise the text, such
// as escape sequences, line breaks and marks that change the direction of
// writing. Names in a profile are not trusted.
func printable(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		switch {
		case r == utf8.RuneError && size == 1:
			_, _ = fmt.Fprintf(&b, `\x%02x`, s[0])
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			b.WriteString(strings.Trim(strconv.QuoteRuneToASCII(r), "'"))
		}
		s = s[size:]
	}
	return b.String()
}
