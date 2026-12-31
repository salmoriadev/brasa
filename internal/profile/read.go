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
	// Records is the number of protobuf fields that become a struct: samples,
	// locations, functions and so on, and the lines and labels inside them. A
	// two-byte record becomes a much larger struct in memory, so limiting bytes
	// alone is not enough.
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
	if err := checkRecords(data, limits); err != nil {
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

// checkRecords refuses, without allocating, a profile that the parser would turn
// into something much larger than its bytes. It counts what becomes a struct or a
// number in a list, at the top level and inside samples and locations, which are
// the only messages with lists of their own.
func checkRecords(data []byte, limits Limits) error {
	records, numbers := 0, 0
	// Go profiles have at most 4 values for each sample.
	maxNumbers := limits.Frames + 4*limits.Records
	for len(data) > 0 {
		top, rest, err := nextField(data)
		if err != nil {
			return err
		}
		data = rest
		records++
		switch top.number {
		case fieldSample, fieldLocation:
			// Another wire type is not a message, and the parser refuses it.
			for inner := top.content; len(inner) > 0 && top.wire == wireBytes; {
				f, rest, err := nextField(inner)
				if err != nil {
					return err
				}
				inner = rest
				if top.number == fieldSample && f.number != fieldLabel {
					numbers += f.varints()
				} else {
					records++
				}
				if records > limits.Records || numbers > maxNumbers {
					return tooMany(limits)
				}
			}
		case fieldComment:
			numbers += top.varints()
		}
		if records > limits.Records || numbers > maxNumbers {
			return tooMany(limits)
		}
	}
	return nil
}

func tooMany(limits Limits) error {
	return fmt.Errorf("%w: more than %d records, or too many numbers in them", ErrTooLarge, limits.Records)
}

// Numbers of profile.proto and of the protobuf encoding.
const (
	fieldSample   = 2  // in a profile
	fieldLocation = 4  // in a profile
	fieldComment  = 13 // in a profile
	fieldLabel    = 3  // in a sample

	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

type field struct {
	number  uint64
	wire    uint64
	content []byte
}

// varints is how many numbers the field has: one, or a packed list.
func (f field) varints() int {
	n := 0
	for _, b := range f.content {
		if b < 0x80 { // the last byte of a number
			n++
		}
	}
	return n
}

// nextField splits the first protobuf field from the rest of data.
func nextField(data []byte) (f field, rest []byte, err error) {
	tag, size := binary.Uvarint(data)
	if size <= 0 {
		return field{}, nil, fmt.Errorf("%w: bad field tag", ErrMalformed)
	}
	data = data[size:]
	f.number, f.wire = tag>>3, tag&7
	var length uint64
	switch f.wire {
	case wireVarint:
		_, size := binary.Uvarint(data)
		if size <= 0 {
			return field{}, nil, fmt.Errorf("%w: bad varint", ErrMalformed)
		}
		length = uint64(size)
	case wireFixed64:
		length = 8
	case wireBytes:
		n, size := binary.Uvarint(data)
		if size <= 0 {
			return field{}, nil, fmt.Errorf("%w: bad field length", ErrMalformed)
		}
		data = data[size:]
		length = n
	case wireFixed32:
		length = 4
	default:
		return field{}, nil, fmt.Errorf("%w: unknown wire type %d", ErrMalformed, f.wire)
	}
	if length > uint64(len(data)) {
		return field{}, nil, fmt.Errorf("%w: truncated field", ErrMalformed)
	}
	f.content = data[:length]
	return f, data[length:], nil
}
