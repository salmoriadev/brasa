// Package backups finds which parts of a file changed since the last copy.
package backups

import (
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"slices"
	"strconv"
)

// Fingerprints returns a number for each block of a file. The last block may be
// shorter.
func Fingerprints(file io.Reader, size int) ([]uint32, error) {
	var sums []uint32
	for {
		block := make([]byte, size)
		n, err := io.ReadFull(file, block)
		if n > 0 {
			sums = append(sums, crc32.ChecksumIEEE(block[:n]))
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return sums, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// Changed returns the positions of the blocks that are new or different.
func Changed(before, now []uint32) []int {
	var blocks []int
	for i, sum := range now {
		if i >= len(before) || before[i] != sum {
			blocks = append(blocks, i)
		}
	}
	return blocks
}

const blockSize = 16 << 10

// New returns the service with some files and the fingerprints of their last
// copies.
func New() http.Handler {
	files := make([][]byte, 3)
	copies := make([][]uint32, len(files))
	for f := range files {
		data := make([]byte, (f+1)*500_000)
		for i := range data {
			data[i] = byte((i * (f + 3) >> 4) % 256)
		}
		sums, err := Fingerprints(bytes.NewReader(data), blockSize)
		if err != nil {
			panic(err) // reading from memory does not fail
		}
		files[f], copies[f] = data, slices.Clone(sums)
		for i := f; i < len(sums); i += 11 {
			copies[f][i]++
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /files/{file}/changes", func(w http.ResponseWriter, r *http.Request) {
		file, err := strconv.Atoi(r.PathValue("file"))
		if err != nil || file < 0 || file >= len(files) {
			http.Error(w, "file not found", http.StatusNotFound)
			return
		}
		sums, err := Fingerprints(bytes.NewReader(files[file]), blockSize)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprintln(w, Changed(copies[file], sums))
	})
	return mux
}
