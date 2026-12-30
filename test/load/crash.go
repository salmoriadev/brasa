package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/salmoriadev/brasa/internal/analyze"
	"github.com/salmoriadev/brasa/internal/cloudlab"
	"github.com/salmoriadev/brasa/internal/collect"
	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

// A subprocess uses its own SDK clients and the same persistent run budget.
// Only the first partial round and the first record run in children. Keep
// the counter alive in the parent and block at the cut until the parent kills.
type childInput struct {
	Target        cloudlab.Target
	Root, Address string
	Services      int
	Visibility    time.Duration
	Worker        bool
}
type checkpoint struct {
	Message store.Collected
	Found   []finding.Finding
}

func crashRound(ctx context.Context, c config, s *services) error {
	s.counter.begin(0)
	// Bypass the in-process interruption hook for this round.
	in := childInput{Target: c.target, Root: c.root, Address: s.address, Services: c.services, Visibility: c.visibility}
	if err := in.killAtCheckpoint(ctx, s.counter); err != nil {
		return fmt.Errorf("collector crash: %w", err)
	}
	s.mu.Lock()
	s.next = 1
	s.mu.Unlock()
	in.Worker = true
	if err := in.killAtCheckpoint(ctx, s.counter); err != nil {
		return fmt.Errorf("worker crash: %w", err)
	}
	return nil
}

func (in childInput) killAtCheckpoint(ctx context.Context, count *counter) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	input, err := json.Marshal(in)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, binary, "crash-child") //nolint:gosec // this executable only
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH")}
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	dec := json.NewDecoder(pipe)
	n := in.Services / 2
	if in.Worker {
		n = 1
	}
	for range n {
		var step checkpoint
		if err = dec.Decode(&step); err != nil {
			cancel()
			return errors.Join(err, cmd.Wait())
		}
		count.count(step.Message, func(t *tally, service int) {
			if in.Worker {
				t.Delivered++
				t.Recorded++
				t.Findings += len(step.Found)
				t.Wrong += differences(count.expected(service), step.Found)
			} else {
				t.Sent++
				t.at = step.Message.CollectedAt
			}
		})
	}
	killErr := cmd.Process.Kill()
	waitErr := cmd.Wait()
	if killErr != nil || ctx.Err() != nil {
		return errors.Join(killErr, ctx.Err())
	}
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGKILL {
		return errors.Join(errors.New("child was not killed by SIGKILL"), waitErr)
	}
	return nil
}

type crashSink struct {
	store.Queue
	store.Findings
	left int // one task at a time in each child
}

func (s *crashSink) Send(ctx context.Context, m store.Collected) error {
	if err := s.Queue.Send(ctx, m); err != nil {
		return err
	}
	s.left--
	if err := json.NewEncoder(os.Stdout).Encode(checkpoint{Message: m}); err != nil {
		return err
	}
	if s.left == 0 {
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (s *crashSink) Record(ctx context.Context, m store.Collected, found []finding.Finding) (bool, error) {
	recorded, err := s.Findings.Record(ctx, m, found)
	if err != nil || !recorded {
		return false, errors.Join(err, errors.New("first record failed"))
	}
	if err := json.NewEncoder(os.Stdout).Encode(checkpoint{Message: m, Found: found}); err != nil {
		return false, err
	}
	<-ctx.Done()
	return false, ctx.Err()
}

func crashChild(ctx context.Context) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var in childInput
	if err = json.NewDecoder(io.LimitReader(os.Stdin, 8192)).Decode(&in); err != nil {
		return err
	}
	addr, err := netip.ParseAddrPort(in.Address)
	if err != nil || !addr.Addr().IsLoopback() || in.Target.Live || in.Target.Validate() != nil || (in.Services != 10 && in.Services != 1000) {
		return errors.New("invalid local crash probe")
	}
	models, err := loadModels(in.Root)
	if err != nil {
		return err
	}
	c := config{target: in.Target}
	storage, closeStorage, err := c.openStorage(ctx)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeStorage()) }()
	sink := &crashSink{Queue: storage.Queue, Findings: storage.Findings, left: in.Services / 2}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if in.Worker {
		var dirs []string
		for _, m := range models {
			dirs = append(dirs, filepath.Join(in.Root, "examples", m.name))
		}
		sources, err := analyze.OpenSources(dirs)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, sources.Close()) }()
		storage.Findings = sink
		analyze.NewWorker(storage, sources, 1, in.Visibility, log).Run(ctx)
	} else {
		fleet := &services{models: models, count: in.Services, address: in.Address, total: 1, done: make(chan struct{}), counter: newCounter(in.Services, nil)}
		limits := collect.DefaultFetchLimits()
		limits.CPUDuration = time.Second
		collector := collect.Collector{Discoverer: &discovery{services: fleet, round: -1}, Fetcher: collect.NewHTTPFetcher(limits), Sink: collect.Sink{Profiles: storage.Profiles, Queue: sink}, Schedule: collect.Schedule{Concurrency: 1}, Log: log}
		collector.Run(ctx)
	}
	return errors.New("child exited before SIGKILL")
}
