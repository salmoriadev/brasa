// Command probe wastes CPU and memory in known ways and writes its own
// profiles, so that the rules are tested with what the Go runtime really
// produces.
package main

import (
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/pprof"
	"strings"
	"sync"
	"time"
)

var sink string

var once = sync.OnceValue(func() bool { return compileMany() })

func compileMany() bool {
	for range 3000 {
		regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)
	}
	return true
}

type report[T any] struct{ rows []T }

//go:noinline
func (r *report[T]) build() string {
	out := ""
	for range r.rows {
		out += "a row of the report;"
	}
	return out
}

//go:noinline
func clean(rows int) string {
	var b strings.Builder
	for range rows {
		b.WriteString("a row of the report;")
	}
	return b.String()
}

//go:noinline
func hot(s string) bool { return regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`).MatchString(s) }

func main() {
	runtime.MemProfileRate = 1024
	dir := os.Args[1]
	cpu, err := os.Create(filepath.Join(dir, "cpu.pb.gz"))
	if err != nil {
		log.Fatal(err)
	}
	if err := pprof.StartCPUProfile(cpu); err != nil {
		log.Fatal(err)
	}
	once()
	r := &report[int]{rows: make([]int, 2000)}
	// Time alone is not enough: on a busy machine, a second may pass with almost
	// no CPU, and then hot does not show up in the profile.
	const minRounds = 20
	start := time.Now()
	for round := 0; round < minRounds || time.Since(start) < time.Second; round++ {
		sink = r.build()
		sink = clean(20000)
		for range 2000 {
			hot("some-words")
		}
	}
	pprof.StopCPUProfile()
	if err := cpu.Close(); err != nil {
		log.Fatal(err)
	}
	heap, err := os.Create(filepath.Join(dir, "heap.pb.gz"))
	if err != nil {
		log.Fatal(err)
	}
	runtime.GC()
	if err := pprof.Lookup("allocs").WriteTo(heap, 0); err != nil {
		log.Fatal(err)
	}
	if err := heap.Close(); err != nil {
		log.Fatal(err)
	}
}
