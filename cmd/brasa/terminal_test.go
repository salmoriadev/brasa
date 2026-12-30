package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

var escape = regexp.MustCompile("\x1b\\[[0-9;]*m")

// added is everything that painter may add to the text.
var added = strings.NewReplacer("✓ ", "", "✗ ", "", "▸ ", "", "  █", "", "█", "", "░", "")

func painted(t *testing.T, text string) string {
	t.Helper()
	var out bytes.Buffer
	p := &painter{w: &out}
	// In small pieces, as the flag package writes.
	for part := range strings.SplitSeq(text, " ") {
		if _, err := p.Write([]byte(part + " ")); err != nil {
			t.Fatal(err)
		}
	}
	flush(p)
	return strings.TrimSuffix(out.String(), " ")
}

func TestPaint(t *testing.T) {
	for line, want := range map[string]string{
		"ACCEPTED: accepted":                             badgeGreen + " ACCEPTED " + reset + bold + " accepted" + reset,
		"REJECTED: tests_missing":                        badgeRed + " REJECTED " + reset + bold + " tests_missing" + reset,
		"NOT DECIDED, the verifier failed: internal":     badgeYellow + " NOT DECIDED " + reset + bold + ", the verifier failed: internal" + reset,
		"build      1.2s  ok":                            "build      " + dim + "1.2s  " + reset + green + "✓ ok" + reset,
		"test       1.2s  failed: tests_failed":          "test       " + dim + "1.2s  " + reset + red + "✗ failed: tests_failed" + reset,
		"  gc-pressure   clean":                          "  gc-pressure   " + green + "clean" + reset,
		"BenchmarkParse *  ns/op  4000  100  -97.50%  1": "BenchmarkParse *  ns/op  4000  100  " + green + "-97.50%" + reset + "  1",
		"BenchmarkParse    B/op   4000  100  +97.50%  1": "BenchmarkParse    B/op   4000  100  " + red + "+97.50%" + reset + "  1",
		"  12.0s  benchmark":                             dim + "  12.0s" + reset + "  " + ember + "▸ benchmark" + reset,
		// Text from a patch cannot pass for a verdict.
		"  | ACCEPTED: accepted": dim + "  | ACCEPTED: accepted" + reset,
	} {
		if got := paint(line); got != want {
			t.Errorf("%q: %q, want %q", line, got, want)
		}
	}
}

func TestBar(t *testing.T) {
	for percent, want := range map[string]int{"0.0": 0, "0.1": 1, "5.0": 1, "22.6": 5, "100.0": 20, "x": 0} {
		if got := strings.Count(bar(percent), "█"); got != want {
			t.Errorf("%s%%: %d blocks, want %d", percent, got, want)
		}
	}
}

// Without the colors and marks, the text is the same that a file gets.
func TestPainterKeepsTheText(t *testing.T) {
	root := filepath.Join("..", "..")
	profiles := filepath.Join(root, "testdata", "profiles", "address-intake")
	args := []string{
		"analyze", "-service", "address-intake", "-source", filepath.Join(root, "examples", "address-intake"),
		"-cpu", filepath.Join(profiles, "cpu.pb.gz"), "-heap", filepath.Join(profiles, "heap.pb.gz"),
	}
	for name, args := range map[string][]string{
		"text": args, "json": append(args[:len(args):len(args)], "-format", "json"),
		"help": {"analyze", "-h"}, "verify": {"verify", "-h"},
	} {
		var plain, stderr bytes.Buffer
		if code := run(t.Context(), args, &plain, &stderr); code != exitOK {
			t.Fatalf("%s: exit code %d: %s", name, code, stderr.String())
		}
		if strings.Contains(plain.String(), "\x1b") {
			t.Errorf("%s: colors in a file", name)
		}
		got := painted(t, plain.String())
		if name == "json" {
			if got != plain.String() {
				t.Errorf("the JSON changed: %q", got)
			}
			continue
		}
		if !strings.Contains(got, ember) {
			t.Errorf("%s: no colors", name)
		}
		if text := added.Replace(escape.ReplaceAllString(got, "")); text != plain.String() {
			t.Errorf("%s: the text changed\n%s", name, text)
		}
	}
}

func TestBannerIsOnlyForPeople(t *testing.T) {
	var file, terminal bytes.Buffer
	writeBanner(&file)
	writeBanner(&painter{w: &terminal})
	if file.Len() != 0 || !strings.Contains(terminal.String(), "AI proposes") {
		t.Errorf("file %q, terminal %q", file.String(), terminal.String())
	}
	lines := strings.Split(banner, "\n")
	if len(lines) != len(bannerColors) {
		t.Errorf("%d lines and %d colors", len(lines), len(bannerColors))
	}
	for _, line := range lines {
		if utf8.RuneCountInString(line) > 76 {
			t.Errorf("%q does not fit in 80 columns", line)
		}
	}
}

func TestColorsAreOnlyForTerminals(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if w := forPerson(f, func(string) string { return "xterm" }); w != f {
		t.Error("a file got colors")
	}
	// The null device is a character device, as a terminal is.
	device, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = device.Close() }()
	for _, tt := range []struct {
		env   map[string]string
		color bool
	}{
		{map[string]string{"TERM": "xterm-256color"}, true},
		{map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}, false},
		{map[string]string{"TERM": "dumb"}, false},
		{nil, false},
	} {
		_, color := forPerson(device, func(name string) string { return tt.env[name] }).(*painter)
		if color != tt.color {
			t.Errorf("%v: color %v", tt.env, color)
		}
	}
}
