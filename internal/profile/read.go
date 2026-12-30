// Package profile reads pprof files that are not trusted and turns their
// samples into stacks that can be compared across deploys and services.
package profile

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	pprof "github.com/google/pprof/profile"
)

// Errors a caller can tell apart with errors.Is.
var (
	ErrTooLarge  = errors.New("profile is too large")
	ErrMalformed = errors.New("malformed profile")
)

// Limits bounds what Read accepts. Every field must be positive.
type Limits struct {
	// FileBytes is the size of the file as received.
	FileBytes int64
	// DecodedBytes is the size after decompression.
	DecodedBytes int64
	// Records is the number of top-level protobuf fields: samples, locations,
	// functions, strings and so on. A two-byte record becomes a much larger
	// struct in memory, so limiting bytes alone is not enough.
	Records int
	// Frames is the sum of the stack depths of all samples. A location is stored
	// once and used by many samples, so a tiny file can have huge stacks.
	Frames int
}

// DefaultLimits are meant to be far above a normal Go profile and low enough
// for a small worker.
func DefaultLimits() Limits {
	return Limits{FileBytes: 16 << 20, DecodedBytes: 64 << 20, Records: 1 << 20, Frames: 1 << 20}
}

// ReadFile reads the pprof file at path.
func ReadFile(path string, limits Limits) (*pprof.Profile, error) {
	f, err := os.Open(path) //nolint:gosec // the caller chooses the profile to read
	if err != nil {
		return nil, fmt.Errorf("open profile: %w", err)
	}
	defer func() { _ = f.Close() }()
	return Read(f, limits)
}

// Read parses a pprof protobuf, gzip-compressed or not. Legacy text formats
// are refused. Any input yields a valid profile or an error, never a panic.
func Read(r io.Reader, limits Limits) (p *pprof.Profile, err error) {
	defer func() {
		// The parser is a third-party library fed with hostile bytes. The fuzz
		// test calls read directly, so this does not hide a panic from it.
		if v := recover(); v != nil {
			p, err = nil, fmt.Errorf("%w: parser panic: %v", ErrMalformed, v)
		}
	}()
	return read(r, limits)
}

func read(r io.Reader, limits Limits) (*pprof.Profile, error) {
	data, err := readAtMost(r, limits.FileBytes)
	if err != nil {
		return nil, fmt.Errorf("read profile: %w", err)
	}
	if bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("%w: gzip header: %w", ErrMalformed, err)
		}
		data, err = readAtMost(gz, limits.DecodedBytes)
		if errors.Is(err, ErrTooLarge) {
			return nil, fmt.Errorf("decompress profile: %w", err)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: decompress: %w", ErrMalformed, err)
		}
	} else if int64(len(data)) > limits.DecodedBytes {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limits.DecodedBytes)
	}
	if err := checkRecords(data, limits.Records); err != nil {
		return nil, err
	}
	// ParseUncompressed, unlike Parse, does not decompress again and does not
	// try the legacy formats.
	p, err := pprof.ParseUncompressed(data)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if err := p.CheckValid(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if err := checkFrames(p, limits.Frames); err != nil {
		return nil, err
	}
	return p, nil
}

// checkFrames adds up the stacks as stackOf expands them.
func checkFrames(p *pprof.Profile, limit int) error {
	frames := 0
	for _, s := range p.Sample {
		for _, loc := range s.Location {
			// One location at a time, so that the sum cannot overflow.
			if frames += max(len(loc.Line), 1); frames > limit {
				return fmt.Errorf("%w: more than %d stack frames", ErrTooLarge, limit)
			}
		}
	}
	return nil
}

func readAtMost(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, limit)
	}
	return data, err
}

// checkRecords walks the top-level protobuf fields without allocating.
func checkRecords(data []byte, limit int) error {
	for n := 0; len(data) > 0; n++ {
		if n >= limit {
			return fmt.Errorf("%w: more than %d records", ErrTooLarge, limit)
		}
		tag, size := binary.Uvarint(data)
		if size <= 0 {
			return fmt.Errorf("%w: bad field tag", ErrMalformed)
		}
		data = data[size:]
		var skip uint64
		switch tag & 7 {
		case 0:
			_, size := binary.Uvarint(data)
			if size <= 0 {
				return fmt.Errorf("%w: bad varint", ErrMalformed)
			}
			skip = uint64(size)
		case 1:
			skip = 8
		case 2:
			length, size := binary.Uvarint(data)
			if size <= 0 {
				return fmt.Errorf("%w: bad field length", ErrMalformed)
			}
			data = data[size:]
			skip = length
		case 5:
			skip = 4
		default:
			return fmt.Errorf("%w: unknown wire type %d", ErrMalformed, tag&7)
		}
		if skip > uint64(len(data)) {
			return fmt.Errorf("%w: truncated field", ErrMalformed)
		}
		data = data[skip:]
	}
	return nil
}
