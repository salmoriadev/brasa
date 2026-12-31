package profile

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	pprof "github.com/google/pprof/profile"

	"github.com/salmoriadev/brasa/internal/profile/profiletest"
)

func encode(t testing.TB, p *pprof.Profile) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := p.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func compress(t testing.TB, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func small() *pprof.Profile {
	return profiletest.CPU(profiletest.S(3, "main.work@main.go:7", "main.main@main.go:3"))
}

// sharedStack has samples that use the same location, with many inlined calls.
func sharedStack(samples, depth int) *pprof.Profile {
	p := small()
	loc, line := p.Sample[0].Location[0], p.Sample[0].Location[0].Line[0]
	loc.Line = nil
	for range depth {
		loc.Line = append(loc.Line, line)
	}
	p.Sample[0].Location = []*pprof.Location{loc}
	for range samples - 1 {
		p.Sample = append(p.Sample, &pprof.Sample{Location: p.Sample[0].Location, Value: p.Sample[0].Value})
	}
	return p
}

func TestFrameLimitIsInclusive(t *testing.T) {
	limits := DefaultLimits()
	limits.Frames = 1000
	if _, err := Read(bytes.NewReader(encode(t, sharedStack(10, 100))), limits); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	// About 200 bytes that would need more than 1 GB.
	data := encode(t, sharedStack(2000, 2000))
	if _, err := Read(bytes.NewReader(data), DefaultLimits()); !errors.Is(err, ErrTooLarge) {
		t.Errorf("%d bytes: error = %v", len(data), err)
	}
}

func TestReadAcceptsCompressedAndPlain(t *testing.T) {
	var plain bytes.Buffer
	if err := small().WriteUncompressed(&plain); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"gzip": encode(t, small()), "plain": plain.Bytes()} {
		p, err := Read(bytes.NewReader(data), DefaultLimits())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(p.Sample) != 1 || p.Sample[0].Value[0] != 3 {
			t.Errorf("%s: unexpected samples: %v", name, p.Sample)
		}
	}
}

func TestReadAcceptsProfileWithoutSamples(t *testing.T) {
	p, err := Read(bytes.NewReader(encode(t, profiletest.CPU())), DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sample) != 0 {
		t.Errorf("samples = %d, want 0", len(p.Sample))
	}
}

// message returns a protobuf field with content, such as a sample.
func message(number uint64, content []byte) []byte {
	data := binary.AppendUvarint(nil, number<<3|2)
	return append(binary.AppendUvarint(data, uint64(len(content))), content...)
}

// The count must accept what a real profile has: a line for each inlined call
// and the values of every sample.
func TestRecordLimitCountsWhatIsInside(t *testing.T) {
	// 4 strings or more, 2 sample types, a mapping at most: the lines dominate.
	data := encode(t, sharedStack(1, 500))
	limits := DefaultLimits()
	limits.Records = 600
	if _, err := Read(bytes.NewReader(data), limits); err != nil {
		t.Errorf("500 lines: %v", err)
	}
	limits.Records = 500
	if _, err := Read(bytes.NewReader(data), limits); !errors.Is(err, ErrTooLarge) {
		t.Errorf("500 lines and the rest of the profile in 500 records: error = %v", err)
	}
}

func TestReadRefuses(t *testing.T) {
	good := encode(t, small())
	var plain bytes.Buffer
	if err := small().WriteUncompressed(&plain); err != nil {
		t.Fatal(err)
	}
	limits := Limits{FileBytes: 1 << 20, DecodedBytes: 1 << 20, Records: 1000, Frames: 1000}
	tests := map[string]struct {
		data []byte
		want error
	}{
		"empty file":          {nil, ErrMalformed},
		"text":                {[]byte("heap profile: 1: 2 [3: 4] @ heap/5\n"), ErrMalformed},
		"truncated gzip":      {good[:len(good)/2], ErrMalformed},
		"gzip header only":    {good[:4], ErrMalformed},
		"truncated protobuf":  {plain.Bytes()[:plain.Len()-3], ErrMalformed},
		"gzip inside gzip":    {compress(t, good), ErrMalformed},
		"file too large":      {make([]byte, 1<<20+1), ErrTooLarge},
		"decompression bomb":  {compress(t, make([]byte, 64<<20)), ErrTooLarge},
		"too many records":    {compress(t, bytes.Repeat([]byte{0x12, 0}, 1001)), ErrTooLarge},
		"too many lines":      {compress(t, message(4, bytes.Repeat([]byte{4<<3 | 2, 0}, 1000))), ErrTooLarge},
		"too many labels":     {compress(t, message(2, bytes.Repeat([]byte{3<<3 | 2, 0}, 1000))), ErrTooLarge},
		"too many frames":     {compress(t, message(2, message(1, bytes.Repeat([]byte{1}, 5001)))), ErrTooLarge},
		"unpacked frames":     {compress(t, message(2, bytes.Repeat([]byte{1 << 3, 1}, 5001))), ErrTooLarge},
		"too many values":     {compress(t, message(2, message(2, bytes.Repeat([]byte{1}, 5001)))), ErrTooLarge},
		"too many comments":   {compress(t, message(13, bytes.Repeat([]byte{1}, 5001))), ErrTooLarge},
		"many small samples":  {compress(t, bytes.Repeat(message(2, message(1, bytes.Repeat([]byte{1}, 60))), 90)), ErrTooLarge},
		"bad field in sample": {message(2, []byte{0x0a, 0x05}), ErrMalformed},
		"shared deep stack":   {encode(t, sharedStack(11, 100)), ErrTooLarge},
		"field length beyond": {[]byte{0x12, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01}, ErrMalformed},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			p, err := Read(bytes.NewReader(tt.data), limits)
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if p != nil {
				t.Error("a refused profile must be nil")
			}
		})
	}
}

func TestReadLimitsAreInclusive(t *testing.T) {
	data := encode(t, small())
	limits := DefaultLimits()
	limits.FileBytes = int64(len(data))
	if _, err := Read(bytes.NewReader(data), limits); err != nil {
		t.Errorf("file at the limit: %v", err)
	}
	limits.FileBytes--
	if _, err := Read(bytes.NewReader(data), limits); !errors.Is(err, ErrTooLarge) {
		t.Errorf("file above the limit: error = %v", err)
	}
}

type panicReader struct{}

func (panicReader) Read([]byte) (int, error) { panic("boom") }

func TestReadTurnsPanicIntoError(t *testing.T) {
	if _, err := Read(panicReader{}, DefaultLimits()); !errors.Is(err, ErrMalformed) {
		t.Errorf("error = %v, want %v", err, ErrMalformed)
	}
}

func TestReadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cpu.pb.gz")
	if _, err := ReadFile(path, DefaultLimits()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: error = %v", err)
	}
	if err := os.WriteFile(path, encode(t, small()), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(path, DefaultLimits()); err != nil {
		t.Error(err)
	}
}

// FuzzRead checks the parser and everything that runs on what it accepts. It
// calls read, without the recover in Read, so that a panic is reported.
func FuzzRead(f *testing.F) {
	good := encode(f, small())
	var plain bytes.Buffer
	if err := small().WriteUncompressed(&plain); err != nil {
		f.Fatal(err)
	}
	heap := profiletest.Heap(profiletest.Sample{Count: 2, Bytes: 64, Stack: []string{"a/b%2ec.(*T[...]).F.func1.2@x.go:1"}})
	for _, seed := range [][]byte{nil, good, good[:len(good)/2], plain.Bytes(), encode(f, heap), {0x12, 0}, {0x1f, 0x8b}} {
		f.Add(seed)
	}
	limits := Limits{FileBytes: 1 << 20, DecodedBytes: 4 << 20, Records: 1 << 16, Frames: 1 << 16}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := read(bytes.NewReader(data), limits)
		if err != nil {
			if p != nil {
				t.Fatal("error with a profile")
			}
			return
		}
		for _, view := range []func(*pprof.Profile) (View, error){CPU, Alloc} {
			v, err := view(p)
			if err != nil {
				continue
			}
			for _, share := range v.Group(func(s Sample) string {
				if len(s.Stack) == 0 {
					return ""
				}
				return s.Stack[0].Function
			}) {
				if !(share.Fraction >= 0 && share.Fraction <= 1) {
					t.Fatalf("share out of range: %v", share.Fraction)
				}
			}
		}
	})
}
