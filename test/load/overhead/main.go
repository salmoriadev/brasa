// Command overhead reads the raw samples of overhead.js and compares the p99 of
// the slots with collection and the ones without, pair by pair.
package main

import (
	"compress/gzip"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/url"
	"os"
	"slices"
	"strconv"
)

const (
	// limit is the largest increase accepted, from docs/avaliacao.md.
	limit = 0.02
	// fewestPairs is when the interval starts to mean something.
	fewestPairs = 20
	resamples   = 10_000
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: overhead samples.csv.gz")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "overhead:", err)
		os.Exit(1)
	}
}

func run(path string, out io.Writer) error {
	f, err := os.Open(path) //nolint:gosec // chosen by whoever runs this
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	s, err := read(gz)
	if err != nil {
		return err
	}
	text, err := s.summary()
	if err != nil {
		return err
	}
	_, err = io.WriteString(out, text)
	return err
}

type slot struct {
	pair int
	with bool
}

type samples struct {
	durations map[slot][]float64 // milliseconds
	// failed are requests of any kind, also outside the measured time.
	failed      int
	dropped     float64
	collections int
}

func read(r io.Reader) (samples, error) {
	s := samples{durations: map[slot][]float64{}}
	rows := csv.NewReader(r)
	header, err := rows.Read()
	if err != nil {
		return s, err
	}
	column := map[string]int{}
	for i, name := range header {
		column[name] = i
	}
	for _, name := range []string{"metric_name", "metric_value", "name", "extra_tags"} {
		if _, ok := column[name]; !ok {
			return s, fmt.Errorf("the samples have no column %q", name)
		}
	}
	for {
		row, err := rows.Read()
		if errors.Is(err, io.EOF) {
			return s, nil
		}
		if err != nil {
			return s, err
		}
		value, err := strconv.ParseFloat(row[column["metric_value"]], 64)
		if err != nil {
			return s, err
		}
		switch row[column["metric_name"]] {
		case "http_req_failed":
			if value != 0 {
				s.failed++
			}
		case "dropped_iterations":
			s.dropped += value
		case "http_req_duration":
			if row[column["name"]] == "collect" {
				s.collections++
				continue
			}
			tags, err := url.ParseQuery(row[column["extra_tags"]])
			if err != nil {
				return s, err
			}
			if tags.Get("pair") == "" {
				continue // between two measured times
			}
			pair, err := strconv.Atoi(tags.Get("pair"))
			if err != nil {
				return s, err
			}
			key := slot{pair, tags.Get("side") == "with"}
			s.durations[key] = append(s.durations[key], value)
		}
	}
}

func (s samples) summary() (string, error) {
	var without, with, changes []float64
	fewest := math.MaxInt
	for pair := range len(s.durations) / 2 {
		a, b := s.durations[slot{pair, false}], s.durations[slot{pair, true}]
		if len(a) == 0 || len(b) == 0 {
			return "", fmt.Errorf("pair %d is not complete", pair)
		}
		fewest = min(fewest, len(a), len(b))
		without, with = append(without, p99(a)), append(with, p99(b))
		// Logarithms make "twice as slow" and "twice as fast" the same distance.
		changes = append(changes, math.Log(p99(b)/p99(a)))
	}
	if len(changes) < 2 {
		return "", errors.New("at least 2 pairs are needed")
	}
	if want := 2 * len(changes); s.collections != want {
		return "", fmt.Errorf("%d profiles were collected, want %d", s.collections, want)
	}
	low, high := interval(changes)
	most := math.Log1p(limit) // the changes are logarithms
	deviation := deviation(changes)
	verdict := "undecided: the interval includes the limit"
	switch {
	case s.failed > 0 || s.dropped > 0:
		verdict = "invalid: there were failed requests or requests that were not sent"
	case len(changes) < fewestPairs:
		verdict = fmt.Sprintf("none: fewer than %d pairs only show that the script works", fewestPairs)
	case high < most:
		verdict = "below the limit"
	case low > most:
		verdict = "above the limit"
	}
	return fmt.Sprintf(`pairs                          %d
requests in the smallest slot  %d
failed / not sent              %d / %.0f
median p99 without collection  %.3f ms
median p99 with collection     %.3f ms
change of the p99              %+.1f%%, 95%% interval from %+.1f%% to %+.1f%%
deviation between pairs        %.1f%%
pairs needed with it           %d
limit                          %+.0f%%
verdict                        %s
`, len(changes), fewest, s.failed, s.dropped, quantile(without, 0.5), quantile(with, 0.5),
		percent(mean(changes)), percent(low), percent(high), 100*deviation, needed(deviation), 100*limit, verdict), nil
}

func percent(log float64) float64 { return 100 * (math.Exp(log) - 1) }

func p99(values []float64) float64 { return quantile(values, 0.99) }

func quantile(values []float64, q float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	return sorted[max(int(math.Ceil(q*float64(len(sorted))))-1, 0)]
}

func mean(values []float64) float64 {
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

func deviation(values []float64) float64 {
	m, sum := mean(values), 0.0
	for _, v := range values {
		sum += (v - m) * (v - m)
	}
	return math.Sqrt(sum / float64(len(values)-1))
}

// needed is how many pairs show, 80% of the time, that an increase that does not
// exist is below the limit: 1.96 for the interval and 0.84 for the 80%.
func needed(deviation float64) int {
	return max(int(math.Ceil(math.Pow((1.96+0.84)*deviation/math.Log(1+limit), 2))), fewestPairs)
}

// interval is a bootstrap of the pairs: the 95% in the middle of the means of
// many draws. The seed is fixed, so the same samples give the same answer.
func interval(changes []float64) (low, high float64) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // statistics, not security
	means := make([]float64, resamples)
	draw := make([]float64, len(changes))
	for i := range means {
		for j := range draw {
			draw[j] = changes[random.IntN(len(changes))]
		}
		means[i] = mean(draw)
	}
	return quantile(means, 0.025), quantile(means, 0.975)
}
