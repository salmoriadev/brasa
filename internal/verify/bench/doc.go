// Package bench decides whether a patch makes a function faster, using only
// the benchmarks that the package already had.
//
// # Measurement
//
// Everything runs through a verify.Runner, one process per command:
//
//  1. The original version is compiled twice: as a normal test binary and with
//     coverage. Coverage is never used to measure time.
//  2. Every benchmark runs for one iteration. The ones that report a result
//     are the reference for both versions. Benchmarks that are skipped are not.
//  3. Each of them runs alone, for one iteration, with coverage. It is a target
//     when it executes the function more often than a run without benchmarks
//     does, which leaves out package initialization and TestMain. Work done in
//     the setup of a benchmark still counts as executing the function.
//  4. The patched version is compiled once.
//  5. Both versions run Count times, interleaved: the original goes first in
//     even rounds and the patched version in odd ones. Each run executes all
//     the benchmarks of the package once and gives one sample of each metric.
//
// Benchmark names in the report do not have the GOMAXPROCS suffix.
//
// # Output
//
// Every measured run must report each benchmark of the reference exactly once,
// with the same standard units, and nothing else. A missing, repeated,
// unexpected, malformed or truncated result is a refusal, never one sample
// more or less: verify.ReasonBaselineUnreliable in the original version and
// verify.ReasonTestsMissing in the patched one, even with exit code 0.
//
// Forged output cannot be fully excluded. The patch runs in the same process
// that measures it, so it could detect the benchmark, disturb the clock or
// print a perfect fake result and exit. The scope check makes this harder and
// a human reviews every pull request.
//
// # Noise
//
// The spread of a sample is its interquartile range over its median. When the
// spread of ns/op in either version exceeds the applicable limit, the
// whole measurement is redone once. The second one replaces the first, which
// is kept in Discarded. Nothing else causes a new measurement, and samples are
// never merged or picked.
//
// A benchmark above its limit is excused when its gain is clear: every patched
// sample is faster than every original one, and the gain is at least ClearGain
// times the larger spread. Noise that small cannot explain such a gain. Only the
// refusal by noise is excused: every rule of the decision still applies. A clear
// loss is not excused, because it ends in a refusal anyway.
//
// # Decision
//
// Samples are compared with the two-sided Mann-Whitney U test of benchmath, the
// one benchstat uses. A difference is significant when p < Alpha. When all the
// values of both versions are equal there is no test, and p is 1. The default spread limit is MaxNoise.
//
// A significant, clear target gain of at least MinGain doubles that limit
// for off-target times and divides their regression alpha by their count
// (Bonferroni). Raw p-values and significance flags stay unchanged. A median
// slowdown of at least MinGain outside the targets always blocks, even
// without significance. Memory and target times keep their original tests.
// Uncertain lists off-target times above MaxNoise or without evidence of
// improvement at the applicable alpha. Small regressions can pass.
//
// The first line that applies gives the reason:
//
//  1. verify.ReasonNoisy: the second measurement is noisy too.
//  2. verify.ReasonSlower: ns/op of a target is significantly worse.
//  3. verify.ReasonGainTooSmall: no target gains MinGain in ns/op, but at least
//     one has a smaller significant gain.
//  4. verify.ReasonNoGain: no target has a significant gain in ns/op.
//  5. verify.ReasonWorseTradeOff: a target gains enough, but some other metric
//     or benchmark violates the regression rules above.
//  6. verify.ReasonAccepted.
//
// So verify.ReasonWorseTradeOff always means that there was a real gain. The
// detail lists the blocking regressions.
package bench
