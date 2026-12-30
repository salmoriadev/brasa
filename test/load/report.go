package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

// report compares what happened with what the simulated services expect.
type report struct {
	Killed         bool
	Services       int
	Complete, Cut  int // rounds
	CollectorStops int
	WorkerStops    map[string]int

	Totals tally
	// Expected are the messages that had to exist: one for each service of a
	// complete round, and the ones that a cut round managed to send.
	Expected int
	// NotCollected are services of a cut round that were left for the next one.
	NotCollected int

	NotSent       int // in a complete round
	NotProcessed  int // sent, but never recorded
	DeadLetters   int
	SentTwice     int // the same collection in more than one message
	RecordedTwice int
	WrongFindings int // in the collections recorded
	Strange       int

	// The last ones come from reading the storage in the end.
	StoredExpected int
	Stored         int
	StoredMissing  int
	StoredExtra    int
	StoredOld      int // not from the last collection sent

	Collecting, Total time.Duration
	MaxMemory         int64
	ServedBytes       int64
	TimedOut          bool
}

// Losses adds up what is missing. The findings are looked for in the storage, so
// one lost message can count here more than once.
func (r report) Losses() int { return r.NotSent + r.NotProcessed + r.StoredMissing + r.StoredOld }

// Duplicates adds up what exists more than once.
func (r report) Duplicates() int { return r.SentTwice + r.RecordedTwice }

// OK says whether everything was as expected.
func (r report) OK() bool {
	return r.Losses()+r.Duplicates()+r.DeadLetters+r.WrongFindings+r.Strange+r.StoredExtra == 0 && !r.TimedOut
}

// judge fills the comparison.
func (c *counter) judge(r *report, records []store.Record) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r.Services, r.Strange = c.services, c.strange
	newest := make([]time.Time, c.services)
	for round, tallies := range c.rounds {
		complete := c.finished[round]
		if complete {
			r.Complete++
		} else {
			r.Cut++
		}
		for service, t := range tallies {
			r.Totals.CPU += t.CPU
			r.Totals.Heap += t.Heap
			r.Totals.Sent += t.Sent
			r.Totals.Delivered += t.Delivered
			r.Totals.Again += t.Again
			r.Totals.Recorded += t.Recorded
			r.Totals.Repeated += t.Repeated
			r.Totals.Findings += t.Findings
			r.WrongFindings += t.Wrong
			switch {
			case complete || t.Sent > 0:
				r.Expected++
			default:
				r.NotCollected++
			}
			if complete && t.Sent == 0 {
				r.NotSent++
			}
			if t.Dead {
				r.DeadLetters++
			} else if t.Sent > 0 && t.Recorded == 0 {
				r.NotProcessed++
			}
			if t.Sent > 1 || t.Delivered > 1 {
				r.SentTwice++
			}
			if t.Recorded > 1 {
				r.RecordedTwice++
			}
			if t.at.After(newest[service]) {
				newest[service] = t.at
			}
		}
	}

	stored := map[string][]store.Occurrence{}
	for _, record := range records {
		for _, o := range record.Occurrences {
			stored[o.Finding.Service] = append(stored[o.Finding.Service], o)
			r.Stored++
		}
	}
	for service := range c.services {
		if newest[service].IsZero() {
			continue
		}
		want := c.expected(service)
		r.StoredExpected += len(want)
		var found []finding.Finding
		for _, o := range stored[serviceName(service)] {
			found = append(found, o.Finding)
			if !o.LastSeen.Equal(newest[service]) {
				r.StoredOld++
			}
		}
		// Every difference is one missing or one extra.
		wrong := differences(want, found)
		missing := (wrong + len(want) - len(found)) / 2
		r.StoredMissing += missing
		r.StoredExtra += wrong - missing
	}
}

func (r report) write(w io.Writer) error {
	var b strings.Builder
	line := func(name string, value any) { fmt.Fprintf(&b, "%-46s %v\n", name, value) }
	perSecond := func(n int, d time.Duration) string { return fmt.Sprintf("%.1f", float64(n)/d.Seconds()) }

	line("simulated services", r.Services)
	if r.Killed {
		line("confirmed SIGKILL", "collector mid-round, worker after record before ack")
	}
	line("rounds complete / cut in the middle", fmt.Sprintf("%d / %d", r.Complete, r.Cut))
	line("collector restarts", r.CollectorStops)
	for _, kind := range stopKinds {
		line("worker restarts, "+kind.String(), r.WorkerStops[kind.String()])
	}
	b.WriteString("\n")
	line("profiles served, CPU / heap", fmt.Sprintf("%d / %d", r.Totals.CPU, r.Totals.Heap))
	line("messages expected / sent", fmt.Sprintf("%d / %d", r.Expected, r.Totals.Sent))
	line("messages delivered / delivered again", fmt.Sprintf("%d / %d", r.Totals.Delivered, r.Totals.Again))
	line("collections recorded / repetitions refused", fmt.Sprintf("%d / %d", r.Totals.Recorded, r.Totals.Repeated))
	line("findings in the recorded collections", r.Totals.Findings)
	line("findings in the storage, expected / found", fmt.Sprintf("%d / %d", r.StoredExpected, r.Stored))
	line("left for the next round by a cut", r.NotCollected)
	b.WriteString("\n")
	line("LOSSES", r.Losses())
	line("  not sent / not processed", fmt.Sprintf("%d / %d", r.NotSent, r.NotProcessed))
	line("  findings missing / old in the storage", fmt.Sprintf("%d / %d", r.StoredMissing, r.StoredOld))
	line("DUPLICATES", r.Duplicates())
	line("  messages / records", fmt.Sprintf("%d / %d", r.SentTwice, r.RecordedTwice))
	line("DEAD LETTERS", r.DeadLetters)
	line("wrong findings / extra in the storage", fmt.Sprintf("%d / %d", r.WrongFindings, r.StoredExtra))
	line("messages with unknown profiles", r.Strange)
	if r.TimedOut {
		b.WriteString("gave up waiting for the messages that were left\n")
	}
	b.WriteString("\n")
	line("time collecting / until the last message", fmt.Sprintf("%s / %s", r.Collecting.Round(time.Millisecond), r.Total.Round(time.Millisecond)))
	line("messages sent per second, while collecting", perSecond(r.Totals.Sent, r.Collecting))
	line("collections recorded per second, in total", perSecond(r.Totals.Recorded, r.Total))
	line("profiles served, MB", fmt.Sprintf("%.1f", float64(r.ServedBytes)/1e6))
	line("largest memory of the whole process, MB", fmt.Sprintf("%.1f", float64(r.MaxMemory)/1e6))
	_, err := io.WriteString(w, b.String())
	return err
}

// writeDetails has one line per service and round.
func (c *counter) writeDetails(w io.Writer) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := csv.NewWriter(w)
	rows := [][]string{{
		"round", "complete", "simulated_service", "cpu_served", "heap_served", "sent", "delivered", "delivered_again",
		"recorded", "repeated", "findings", "findings_expected", "wrong_findings", "dead_letter",
	}}
	for round, tallies := range c.rounds {
		for service, t := range tallies {
			row := []string{strconv.Itoa(round), strconv.FormatBool(c.finished[round]), serviceName(service)}
			for _, n := range []int{t.CPU, t.Heap, t.Sent, t.Delivered, t.Again, t.Recorded, t.Repeated, t.Findings, len(c.expected(service)), t.Wrong} {
				row = append(row, strconv.Itoa(n))
			}
			rows = append(rows, append(row, strconv.FormatBool(t.Dead)))
		}
	}
	return out.WriteAll(rows)
}
