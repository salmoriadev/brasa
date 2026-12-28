package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/salmoriadev/brasa/internal/collect"
	"github.com/salmoriadev/brasa/internal/finding"
)

const examplesModule = "github.com/salmoriadev/brasa/examples/"

// expected is a finding that must be recorded.
type expected struct {
	rule finding.RuleID
	// function is empty when the documentation does not name one.
	function string
}

// model is a real service whose real profiles many simulated services answer
// with.
type model struct {
	name string
	// findings come from examples/README.md, not from a run of the rules.
	findings  []expected
	cpu, heap []byte
}

func loadModels(root string) ([]model, error) {
	models := []model{
		{name: "address-intake", findings: []expected{{finding.RuleRegexHot, examplesModule + "address-intake/address.Parse"}, {finding.RuleGCPressure, ""}}},
		{name: "invoice-export", findings: []expected{{finding.RuleConcatLoop, examplesModule + "invoice-export/invoice.Render"}, {finding.RuleGCPressure, ""}}},
		{name: "product-search", findings: []expected{{finding.RuleGCPressure, ""}}},
		{name: "shipping-quote"},
	}
	for i := range models {
		m := &models[i]
		for file, data := range map[string]*[]byte{"cpu.pb.gz": &m.cpu, "heap.pb.gz": &m.heap} {
			var err error
			if *data, err = os.ReadFile(filepath.Join(root, "testdata", "profiles", m.name, file)); err != nil { //nolint:gosec // chosen by whoever runs this
				return nil, err
			}
			if _, err := mark(*data, ""); err != nil {
				return nil, fmt.Errorf("%s of %s: %w", file, m.name, err)
			}
		}
	}
	return models, nil
}

// mark writes a comment in the gzip header. The profile inside stays the same,
// but the file gets a content, and so an identifier in the storage, of its own.
// This is what lets the counter follow each profile through the system.
func mark(file []byte, comment string) ([]byte, error) {
	const headerSize, flagsAt, hasComment = 10, 3, 0x10
	if len(file) < headerSize || file[0] != 0x1f || file[1] != 0x8b || file[flagsAt] != 0 {
		return nil, errors.New("not a gzip file with a simple header")
	}
	marked := make([]byte, 0, len(file)+len(comment)+1)
	marked = append(marked, file[:headerSize]...)
	marked[flagsAt] |= hasComment
	marked = append(marked, comment...)
	marked = append(marked, 0)
	return append(marked, file[headerSize:]...), nil
}

// services are the simulated services. They share one HTTP server and differ by
// the path. They also play the part of the discovery, which is how they know the
// round of every request and when a round is over.
type services struct {
	models []model
	count  int
	// hold is how long a CPU profile takes. 0 answers at once.
	hold    time.Duration
	counter *counter
	address string

	// total is how many rounds are started, and cut how many of them, the even
	// ones from 0, are interrupted in the middle.
	total, cut int
	done       chan struct{} // closed after the last round

	mu sync.Mutex
	// next is the number of the next round.
	next int
	// interrupt stops the collector that is running.
	interrupt context.CancelFunc
	// answered is how many CPU profiles the current round had.
	answered int
}

func (s *services) model(i int) model    { return s.models[i%len(s.models)] }
func (s *services) isCut(round int) bool { return round%2 == 0 && round/2 < s.cut }

// discovery is the discovery of one run of the collector.
type discovery struct {
	*services
	round int // -1 before the first one
}

// Discover starts a round. The collector never overlaps rounds, so asking for
// another one means that the previous one is complete.
func (d *discovery) Discover(ctx context.Context) ([]collect.Target, error) {
	if d.round >= 0 {
		d.counter.complete(d.round)
	}
	d.mu.Lock()
	if d.next == d.total {
		d.mu.Unlock()
		close(d.done)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	d.round = d.next
	d.next++
	d.answered = 0
	d.mu.Unlock()
	d.counter.begin(d.round)

	targets := make([]collect.Target, d.count)
	for i := range targets {
		name := serviceName(i)
		targets[i] = collect.Target{
			Service: name, Namespace: "simulated", Pod: name + "-0", Module: examplesModule + d.model(i).name,
			BaseURL: fmt.Sprintf("http://%s/%d/%d/debug/pprof", d.address, d.round, i),
			Pods:    []collect.Pod{{Namespace: "simulated", Name: name + "-0"}},
		}
	}
	return targets, nil
}

func (s *services) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{round}/{service}/debug/pprof/{kind}", func(w http.ResponseWriter, r *http.Request) {
		round, roundErr := strconv.Atoi(r.PathValue("round"))
		service, serviceErr := strconv.Atoi(r.PathValue("service"))
		kind := r.PathValue("kind")
		if roundErr != nil || serviceErr != nil || service < 0 || service >= s.count || (kind != "profile" && kind != "heap") {
			http.NotFound(w, r)
			return
		}
		file := s.model(service).heap
		if kind == "profile" {
			file = s.model(service).cpu
			if !wait(r.Context(), s.hold) {
				return
			}
		}
		file, err := mark(file, strings.Join([]string{"simulated", r.PathValue("round"), r.PathValue("service"), kind}, " "))
		if err != nil {
			http.Error(w, "damaged profile", http.StatusInternalServerError)
			return
		}
		s.counter.offer(file, round, service, kind == "profile")
		if _, err := w.Write(file); err != nil { //nolint:gosec // a binary file
			return
		}
		s.counter.served(round, service, kind == "profile")
		if kind == "profile" {
			s.maybeInterrupt(round)
		}
	})
	return mux
}

// maybeInterrupt stops the collector once half of a round to be cut was answered.
func (s *services) maybeInterrupt(round int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if round != s.next-1 || !s.isCut(round) {
		return
	}
	s.answered++
	if s.answered == max(s.count/2, 1) {
		s.interrupt()
	}
}

// wait returns false if ctx ends first.
func wait(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
