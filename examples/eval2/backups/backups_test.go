package backups

import (
	"bytes"
	"errors"
	"hash/crc32"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func TestFingerprints(t *testing.T) {
	sum := func(s string) uint32 { return crc32.ChecksumIEEE([]byte(s)) }
	for text, want := range map[string][]uint32{
		"":        nil,
		"abc":     {sum("abc")},
		"abcd":    {sum("abcd")},
		"abcdefg": {sum("abcd"), sum("efg")},
	} {
		got, err := Fingerprints(iotest.OneByteReader(strings.NewReader(text)), 4)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("Fingerprints(%q) = %v, %v, want %v", text, got, err, want)
		}
	}
	failure := errors.New("disk failure")
	if _, err := Fingerprints(io.MultiReader(strings.NewReader("abcde"), iotest.ErrReader(failure)), 4); !errors.Is(err, failure) {
		t.Errorf("error = %v, want %v", err, failure)
	}
}

func TestChanged(t *testing.T) {
	if got := Changed([]uint32{1, 2, 3}, []uint32{1, 5, 3, 4}); !slices.Equal(got, []int{1, 3}) {
		t.Errorf("Changed = %v, want [1 3]", got)
	}
	if got := Changed([]uint32{1, 2}, []uint32{1}); len(got) != 0 {
		t.Errorf("Changed of a shorter file = %v", got)
	}
}

func BenchmarkFingerprints(b *testing.B) {
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<13)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Fingerprints(bytes.NewReader(data), 1<<12); err != nil {
			b.Fatal(err)
		}
	}
}
