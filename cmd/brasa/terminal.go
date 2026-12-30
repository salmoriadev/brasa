package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// The output is always plain text. When a person is reading it, painter adds
// the colors at the very end, so files, pipes and tests get the text alone.

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	ember  = "\x1b[38;5;208m"
	// Badges have their own background.
	badgeGreen  = "\x1b[1;30;42m"
	badgeRed    = "\x1b[1;97;41m"
	badgeYellow = "\x1b[1;30;43m"
)

const banner = `██████╗ ██████╗  █████╗ ███████╗ █████╗
██╔══██╗██╔══██╗██╔══██╗██╔════╝██╔══██╗
██████╔╝██████╔╝███████║███████╗███████║
██╔══██╗██╔══██╗██╔══██║╚════██║██╔══██║
██████╔╝██║  ██║██║  ██║███████║██║  ██║
╚═════╝ ╚═╝  ╚═╝╚═╝  ╚═╝╚══════╝╚═╝  ╚═╝`

// bannerColors go from flame to ember, one for each line.
var bannerColors = []int{226, 220, 214, 208, 202, 196}

// writeBanner writes nothing unless w is a painter.
func writeBanner(w io.Writer) {
	p, ok := w.(*painter)
	if !ok {
		return
	}
	var b strings.Builder
	b.WriteString("\n")
	for i, line := range strings.Split(banner, "\n") {
		_, _ = fmt.Fprintf(&b, "  \x1b[38;5;%dm%s%s\n", bannerColors[i], line, reset)
	}
	b.WriteString("\n  " + bold + "AI proposes, measurement decides." + reset + "\n\n")
	_, _ = io.WriteString(p.w, b.String())
}

// forPerson wraps f with a painter when it is a terminal that accepts colors.
// See https://no-color.org.
func forPerson(f *os.File, getenv func(string) string) io.Writer {
	info, err := f.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 || getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" || getenv("TERM") == "" {
		return f
	}
	return &painter{w: f}
}

// painter colors each complete line. The text must already be safe for a
// terminal: painter only adds to it.
type painter struct {
	w    io.Writer
	rest []byte
}

func (p *painter) Write(text []byte) (int, error) {
	p.rest = append(p.rest, text...)
	end := bytes.LastIndexByte(p.rest, '\n') + 1
	if end == 0 {
		return len(text), nil
	}
	var b strings.Builder
	for line := range strings.Lines(string(p.rest[:end])) {
		b.WriteString(paint(strings.TrimSuffix(line, "\n")) + "\n")
	}
	p.rest = append([]byte(nil), p.rest[end:]...)
	if _, err := io.WriteString(p.w, b.String()); err != nil {
		return 0, err
	}
	return len(text), nil
}

// flush writes a last line without an end.
func flush(w io.Writer) {
	if p, ok := w.(*painter); ok && len(p.rest) > 0 {
		_, _ = p.w.Write(p.rest)
		p.rest = nil
	}
}

const steps = `prepare|scope|baseline|build|vet|test|benchmark|mutation`

var (
	quotedLine   = regexp.MustCompile(`^  \| `)
	verdictLine  = regexp.MustCompile(`^(ACCEPTED|REJECTED|NOT DECIDED|NO PATCH)([:,].*)$`)
	stepLine     = regexp.MustCompile(`^((?:` + steps + `) +)([\d.]+s +)(ok|failed: .*)$`)
	progressLine = regexp.MustCompile(`^( *[\d.]+s)  ([a-z]+)$`)
	ruleLine     = regexp.MustCompile(`^(  [a-z-]+ +)(found|clean|INSUFFICIENT DATA)( .*)?$`)
	findingLine  = regexp.MustCompile(`^(  \d+\. )([a-z-]+)(: )([\d.]+)(%.*)$`)
	compareLine  = regexp.MustCompile(`^(\S+(?: \*)? +(?:ns/op|B/op|allocs/op) .* )([+-][\d.]+%)( +\S+)$`)
	labelLine    = regexp.MustCompile(`^( *(?:service|module|function|file|stack|fingerprint|finding|commit|machine|author|usage)  +)(.*)$`)
	flagLine     = regexp.MustCompile(`^(  -[a-z-]+)(.*)$`)
	commandLine  = regexp.MustCompile(`^(  (?:analyze|verify|propose|publish) +)(.*)$`)
	headingLine  = regexp.MustCompile(`^(?:Rules|Findings, .*|No findings|usage: .*|benchmark +metric .*)$`)
	errorLine    = regexp.MustCompile(`^(brasa(?: [a-z]+)?:)(.*)$`)
)

// paint colors one line. Lines that it does not know, as in JSON, stay as they
// are.
func paint(line string) string {
	// Quoted text comes from the patch, and must never look like a verdict.
	if quotedLine.MatchString(line) {
		return dim + line + reset
	}
	if m := verdictLine.FindStringSubmatch(line); m != nil {
		badge := map[string]string{"ACCEPTED": badgeGreen, "REJECTED": badgeRed, "NOT DECIDED": badgeYellow, "NO PATCH": badgeYellow}[m[1]]
		return badge + " " + m[1] + " " + reset + bold + strings.TrimPrefix(m[2], ":") + reset
	}
	if m := stepLine.FindStringSubmatch(line); m != nil {
		if m[3] == "ok" {
			return m[1] + dim + m[2] + reset + green + "✓ ok" + reset
		}
		return m[1] + dim + m[2] + reset + red + "✗ " + m[3] + reset
	}
	if m := progressLine.FindStringSubmatch(line); m != nil {
		return dim + m[1] + reset + "  " + ember + "▸ " + m[2] + reset
	}
	if m := ruleLine.FindStringSubmatch(line); m != nil {
		color := map[string]string{"found": ember, "clean": green, "INSUFFICIENT DATA": yellow}[m[2]]
		return m[1] + color + m[2] + reset + m[3]
	}
	if m := findingLine.FindStringSubmatch(line); m != nil {
		return m[1] + bold + ember + m[2] + reset + m[3] + bold + m[4] + reset + m[5] + "  " + bar(m[4])
	}
	if m := compareLine.FindStringSubmatch(line); m != nil {
		color := red
		if m[2][0] == '-' {
			color = green
		}
		return m[1] + color + m[2] + reset + m[3]
	}
	if m := labelLine.FindStringSubmatch(line); m != nil {
		return dim + m[1] + reset + m[2]
	}
	if m := flagLine.FindStringSubmatch(line); m != nil {
		return ember + m[1] + reset + m[2]
	}
	if m := commandLine.FindStringSubmatch(line); m != nil {
		return ember + m[1] + reset + m[2]
	}
	if headingLine.MatchString(line) {
		return bold + line + reset
	}
	if m := errorLine.FindStringSubmatch(line); m != nil {
		return red + m[1] + reset + m[2]
	}
	return line
}

// bar draws a share from 0 to 100, one block for each 5%, rounded up so that a
// finding is never empty.
func bar(percent string) string {
	const size = 20
	share, err := strconv.ParseFloat(percent, 64)
	if err != nil {
		return ""
	}
	full := 0
	for full < size && float64(full)*100/size < share {
		full++
	}
	return ember + strings.Repeat("█", full) + reset + dim + strings.Repeat("░", size-full) + reset
}
