package fleet

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/salmoriadev/brasa/internal/finding"
)

// JSON returns the report as indented JSON that is safe to print on a terminal.
func (r Report) JSON() ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(r); err != nil {
		return nil, fmt.Errorf("encode the report: %w", err)
	}
	// JSON allows some control characters as they are, such as U+009B, which
	// starts a terminal sequence. They can only be inside strings, where an
	// escape means the same.
	var out []byte
	for _, c := range buf.String() {
		switch {
		case c == '\n' || unicode.IsPrint(c):
			out = utf8.AppendRune(out, c)
		case c > 0xffff:
			high, low := utf16.EncodeRune(c)
			out = fmt.Appendf(out, `\u%04x\u%04x`, high, low)
		default:
			out = fmt.Appendf(out, `\u%04x`, c)
		}
	}
	return out, nil
}

// Text returns the report for a person to read.
func (r Report) Text() []byte {
	var b bytes.Buffer
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }

	line("Same code, most wasted cores first. Each one takes one fix.")
	if len(r.SameCode) == 0 {
		line("  none")
	}
	for i, g := range r.SameCode {
		line("")
		line("  %d. %s: %s in %s", i+1, Printable(string(g.Rule)), g.amount(), count(len(g.Services), "service"))
		line("     function     %s", Printable(cmp.Or(g.Code.Function, "unknown")))
		line("     module       %s", Printable(cmp.Or(g.Code.Module, "unknown")))
		if g.Code.File != "" {
			line("     file         %s:%d", Printable(g.Code.File), g.Code.Line)
		}
		line("     state        %s", Printable(string(g.Code.State)))
		line("     fingerprint  %s", Printable(g.Code.Fingerprint))
		for _, o := range g.Occurrences {
			line("     %s", o.text(g.Rule))
		}
	}

	line("")
	line("Same pattern, most wasted cores first. Each place takes its own fix.")
	if len(r.SamePattern) == 0 {
		line("  none")
	}
	for i, g := range r.SamePattern {
		line("  %d. %s: %s in %s and %s", i+1, Printable(string(g.Rule)), g.amount(),
			count(len(g.Services), "service"), count(g.Places, "place"))
	}

	if len(r.Signals) > 0 {
		line("")
		line("Signals of the whole process. Do not add them to the waste above.")
	}
	for _, g := range r.Signals {
		line("  %s: %s in %s", Printable(string(g.Rule)), g.amount(), count(len(g.Services), "service"))
		for _, o := range g.Occurrences {
			line("     %s", o.text(g.Rule))
		}
	}

	gone := func(title string, list []Gone) {
		if len(list) == 0 {
			return
		}
		line("")
		line("%s", title)
		for _, g := range list {
			checked := "never"
			if !g.LastChecked.IsZero() {
				checked = moment(g.LastChecked)
			}
			line("  %s, %s in %s, last checked %s", Printable(string(g.Rule)), Printable(cmp.Or(g.Function, "the whole process")),
				Printable(cmp.Or(g.Module, "an unknown module")), checked)
			line("     %s", g.text(g.Rule))
		}
	}
	gone("Fixed: a later check did not find it. The code may also be called less now.", r.Fixed)
	gone("Not seen: no recent answer about the service. This does not mean fixed.", r.NotSeen)

	if len(r.Undecided) > 0 {
		line("")
		line("Insufficient data. This is not a clean result.")
	}
	for _, u := range r.Undecided {
		line("  %s, %s: %s", Printable(u.Service), Printable(cmp.Or(string(u.Rule), "every rule")), Printable(u.Detail))
	}

	line("")
	line("Cores assume that the pods of a service are alike. An unknown number of pods counts as 1.")
	if r.Superseded > 0 {
		line("%s left out: the service has a newer finding of the same rule.", count(r.Superseded, "old occurrence"))
	}
	if r.Truncated {
		line("INCOMPLETE: there are more findings than the ones that were read.")
	}
	return b.Bytes()
}

// amount never shows an unknown value as zero.
func (g Group) amount() string {
	known := len(g.Occurrences) - g.UnknownCores - g.NotCPU
	var parts []string
	if known > 0 {
		parts = append(parts, fmt.Sprintf("%.3f cores", g.KnownCores))
	}
	if g.UnknownCores > 0 {
		parts = append(parts, fmt.Sprintf("%d unknown", g.UnknownCores))
	}
	if g.NotCPU > 0 {
		parts = append(parts, fmt.Sprintf("%d not CPU time", g.NotCPU))
	}
	return strings.Join(parts, " + ")
}

func (o Occurrence) text(rule finding.RuleID) string {
	cores := "unknown cores"
	switch {
	case !cpuTime(rule, o.Resource):
		cores = "not CPU time"
	case o.Cores != nil:
		cores = fmt.Sprintf("%.3f cores", *o.Cores)
	}
	return fmt.Sprintf("- %s: %s, %.1f%% of %s, last seen %s",
		Printable(o.Service), cores, 100*o.Share, resourceName(o.Resource), moment(o.LastSeen))
}

func moment(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05Z") }

func resourceName(r finding.Resource) string {
	switch r {
	case finding.ResourceCPU:
		return "its sampled CPU time"
	case finding.ResourceAlloc:
		return "its allocated bytes"
	case finding.ResourcePeriods:
		return "the periods of its CPU limit"
	}
	return Printable(string(r))
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// Printable escapes what could control a terminal or disguise the text, such as
// escape sequences, line breaks and marks that change the direction of writing.
// Names in a profile are not trusted.
func Printable(s string) string {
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
