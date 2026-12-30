package bench

import (
	"fmt"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
)

func TestNoiseRule(t *testing.T) {
	if os.Getenv("BRASA_NOISE") != "1" {
		t.Skip("offline simulation")
	}
	rng := rand.New(rand.NewPCG(70, 5))
	cfg := verify.DefaultBenchmarkConfig()
	fmt.Println("n,noise,gain,loss,A,B,C")
	for _, n := range []int{1, 5, 20, 72} {
		for _, noise := range []int{1, 3, 6, 10} {
			for _, scenario := range [][2]int{{0, 0}, {5, 0}, {20, 0}, {20, 2}, {20, 5}, {20, 20}} {
				gain, loss := scenario[0], scenario[1]
				if n == 1 && loss > 0 {
					continue
				}
				var counts [3]int
				for range simulatedTrials {
					var verdict [3]verify.Reason
					for round := range 2 {
						cs := make([]verify.Comparison, n)
						for i := range cs {
							factor := 100
							if i == 0 {
								factor -= gain
							} else if i == 1 {
								factor += loss
							}
							deviation := float64(noise) / 100
							b, c := noisyRuns(rng, 1000, deviation), noisyRuns(rng, float64(factor*10), deviation)
							start := round * cfg.Count
							var err error
							cs[i], err = compareMetric(strconv.Itoa(i), verify.MetricTime, i == 0, b[start:start+cfg.Count], c[start:start+cfg.Count], cfg.Alpha)
							if err != nil {
								t.Fatal(err)
							}
						}
						for rule := range verdict {
							if round == 0 || verdict[rule] == verify.ReasonNoisy {
								verdict[rule] = experiment(cs, cfg, rule)
							}
						}
					}
					for i, v := range verdict {
						if v == verify.ReasonAccepted {
							counts[i]++
						}
					}
				}
				fmt.Printf("%d,%d,%d,%d,%d,%d,%d\n", n, noise, gain, loss, counts[0], counts[1], counts[2])
			}
		}
	}
}

func experiment(cs []verify.Comparison, cfg verify.BenchmarkConfig, rule int) verify.Reason {
	target := cs[0]
	clear := better(target) && -target.Delta >= cfg.MinGain && slices.Max(target.Candidate) < slices.Min(target.Base) && len(verify.Noisy(cs[:1], 0, cfg.ClearGain)) == 0
	relaxed := rule == 1 || rule == 2 && clear
	limit := cfg.MaxNoise
	if relaxed {
		limit *= 2
	}
	if len(verify.Noisy(cs[:1], cfg.MaxNoise, cfg.ClearGain)) > 0 || len(verify.Noisy(cs[1:], limit, cfg.ClearGain)) > 0 {
		return verify.ReasonNoisy
	}
	if rule != 0 {
		cs = slices.Clone(cs)
		for i := 1; i < len(cs); i++ {
			if cs[i].Delta >= cfg.MinGain {
				return verify.ReasonWorseTradeOff
			}
			if relaxed {
				cs[i].Significant = cs[i].P < cfg.Alpha/float64(len(cs)-1)
			}
		}
	}
	reason, _ := decide(cs, cfg.MinGain)
	return reason
}
