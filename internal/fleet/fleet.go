// Package fleet groups the findings of every service, to show what repeats and
// what to fix first.
package fleet

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/rules"
	"github.com/salmoriadev/brasa/internal/store"
)

// Report is the fleet seen from its findings. A service without findings is not
// in it, and that alone does not mean that the service is clean.
type Report struct {
	// SameCode has one group per fingerprint. Each one takes one fix, no matter
	// how many services run the code.
	SameCode []Group `json:"same_code"`
	// SamePattern has one group per rule. Every place in it takes its own fix.
	// It holds the same CPU as SameCode, seen in another way, so the two must
	// not be added.
	SamePattern []Group `json:"same_pattern"`
	// Signals has one group per rule that describes the whole process and not a
	// place to fix. They are never part of the groups above:
	//
	//   - gc-pressure is mostly a symptom. The CPU that the collector takes is
	//     caused by the allocations of the code, including the code that other
	//     rules found, and a goroutine that helps the collector while it
	//     compiles a regular expression is in the same sample for both rules.
	//     Fixing the cause also reduces it, so it is shown apart.
	//   - cpu-throttled counts periods of the CPU limit and not CPU time, so it
	//     has no cores at all.
	Signals []Group `json:"signals"`
	// Fixed lists what a later complete check of the same rule did not find
	// anymore. It may also be code that is now called less.
	Fixed []Gone `json:"fixed"`
	// NotSeen lists findings of services without a recent answer: stopped, not
	// collected, or with too little work. Nothing says that they were fixed.
	NotSeen []Gone `json:"not_seen"`
	// Superseded is how many old occurrences were left out. See current.
	Superseded int `json:"superseded"`
	// Undecided lists what could not be analyzed, when the caller knows it. The
	// stored findings do not say.
	Undecided []Undecided `json:"undecided"`
	// Truncated means that there are more findings than the ones that were read.
	Truncated bool `json:"truncated"`
}

// Group is a set of findings that belong together, most wasted cores first.
type Group struct {
	Rule finding.RuleID `json:"rule"`
	// Code is nil in a group by rule.
	Code *Code `json:"code,omitempty"`
	// Places is the number of different fingerprints.
	Places int `json:"places"`
	// Services are ordered by name, without repetition.
	Services []string `json:"services"`
	// KnownCores adds up the occurrences that have a value. The real total is
	// larger when UnknownCores is not 0.
	KnownCores float64 `json:"known_cores"`
	// UnknownCores is how many occurrences waste CPU time in an unknown amount.
	UnknownCores int `json:"unknown_cores"`
	// NotCPU is how many occurrences do not measure CPU time, such as allocated
	// bytes. They have no cores to add, which is not the same as wasting none.
	NotCPU      int          `json:"not_cpu"`
	Occurrences []Occurrence `json:"occurrences"`
}

// Code is what the occurrences of one fingerprint share.
type Code struct {
	Fingerprint string `json:"fingerprint"`
	Module      string `json:"module"`
	Function    string `json:"function"`
	// File and Line are the ones of the first occurrence. Other services may
	// have another version of the code.
	File  string      `json:"file"`
	Line  int64       `json:"line"`
	State store.State `json:"state"`
}

// Occurrence is one finding in one service.
type Occurrence struct {
	Service     string           `json:"service"`
	Fingerprint string           `json:"fingerprint"`
	Function    string           `json:"function"`
	Resource    finding.Resource `json:"resource"`
	Share       float64          `json:"share"`
	Samples     int64            `json:"samples"`
	// Cores is nil when unknown and when the resource is not CPU time.
	Cores    *float64  `json:"cores"`
	LastSeen time.Time `json:"last_seen"`
}

// Gone is a finding that is not part of the current waste.
type Gone struct {
	Rule   finding.RuleID `json:"rule"`
	Module string         `json:"module"`
	Occurrence
	// LastChecked is the last complete answer of the rule about the service. It
	// is zero when there is none.
	LastChecked time.Time `json:"last_checked,omitzero"`
}

// Undecided is a rule that had no answer for a service.
type Undecided struct {
	Service string `json:"service"`
	// Rule is empty when no rule could run.
	Rule   finding.RuleID `json:"rule"`
	Detail string         `json:"detail"`
}

// FromOutcomes returns the rules that had insufficient data for a service.
func FromOutcomes(service string, outcomes []rules.Outcome) []Undecided {
	var out []Undecided
	for _, o := range outcomes {
		if o.Status == rules.StatusInsufficientData {
			out = append(out, Undecided{Service: service, Rule: o.Rule, Detail: o.Detail})
		}
	}
	return out
}

// states are all the states, because waste with an open pull request, or with a
// refused patch, is still waste. A finding usually moves towards the end of the
// list, so reading in this order can find it twice but seldom misses it.
var states = []store.State{
	store.StateFailed, store.StateOpen, store.StateProposing,
	store.StateVerifying, store.StatePROpen, store.StateRejected,
}

// Load reads up to limit findings of each state. truncated says that there were
// more.
func Load(ctx context.Context, findings store.Findings, limit int) (records []store.Record, truncated bool, err error) {
	for _, state := range states {
		found, err := findings.ByState(ctx, state, limit+1)
		if err != nil {
			return nil, false, err
		}
		if len(found) > limit {
			found, truncated = found[:limit], true
		}
		records = append(records, found...)
	}
	return records, truncated, nil
}

const (
	// fixedAfter is how long a finding must be missing from the checks to count
	// as fixed. It is 3 rounds of the collector, because one short profile can
	// miss code that is close to the threshold.
	fixedAfter = 15 * time.Minute
	// notSeenAfter is how old the last news of a service can be: 12 rounds.
	notSeenAfter = time.Hour
)

// Checks has, for each service, the last complete answer of each rule.
type Checks map[string]map[finding.RuleID]time.Time

// LoadChecks reads the checks of every service in the records.
func LoadChecks(ctx context.Context, findings store.Findings, records []store.Record) (Checks, error) {
	checks := Checks{}
	for _, r := range records {
		for _, o := range r.Occurrences {
			service := o.Finding.Service
			if checks[service] != nil {
				continue
			}
			found, err := findings.Checks(ctx, service)
			if err != nil {
				return nil, err
			}
			checks[service] = found
		}
	}
	return checks, nil
}

// NewAt is New for a storage that keeps findings over time. It takes out of the
// waste what was fixed and what has no recent news.
func NewAt(records []store.Record, checks Checks, now time.Time) Report {
	kept, fixed, notSeen := split(records, checks, now)
	report := New(kept)
	report.Fixed, report.NotSeen = fixed, notSeen
	return report
}

func split(records []store.Record, checks Checks, now time.Time) (kept []store.Record, fixed, notSeen []Gone) {
	fixed, notSeen = []Gone{}, []Gone{}
	unique, newest := latest(records)
	for _, r := range unique {
		r.Occurrences = slices.DeleteFunc(slices.Clone(r.Occurrences), func(o store.Occurrence) bool {
			checked := checks[o.Finding.Service][r.Rule]
			gone := Gone{Rule: r.Rule, Module: o.Finding.Module, Occurrence: occurrence(r, o), LastChecked: checked}
			news := newest[place{r.Rule, o.Finding.Service}]
			if checked.After(news) {
				news = checked
			}
			switch {
			case checked.Sub(o.LastSeen) >= fixedAfter:
				fixed = append(fixed, gone)
			case now.Sub(news) > notSeenAfter:
				notSeen = append(notSeen, gone)
			default:
				return false
			}
			return true
		})
		if len(r.Occurrences) > 0 {
			kept = append(kept, r)
		}
	}
	for _, list := range [][]Gone{fixed, notSeen} {
		slices.SortFunc(list, func(a, b Gone) int {
			return cmp.Or(b.LastSeen.Compare(a.LastSeen), cmp.Compare(a.Service, b.Service),
				cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Fingerprint, b.Fingerprint))
		})
	}
	return kept, fixed, notSeen
}

// New groups the findings, all of them taken as current. The order of records
// does not change the result.
func New(records []store.Record) Report {
	records, superseded := current(records)
	report := Report{
		SameCode: []Group{}, SamePattern: []Group{}, Signals: []Group{},
		Fixed: []Gone{}, NotSeen: []Gone{},
		Superseded: superseded, Undecided: []Undecided{},
	}
	byRule := map[finding.RuleID]*Group{}
	for _, r := range records {
		g := byRule[r.Rule]
		if g == nil {
			g = &Group{Rule: r.Rule}
			byRule[r.Rule] = g
		}
		code := Group{Rule: r.Rule}
		for _, o := range r.Occurrences {
			code.Occurrences = append(code.Occurrences, occurrence(r, o))
		}
		g.Occurrences = append(g.Occurrences, code.Occurrences...)
		if signal(r.Rule) {
			continue
		}
		code.total()
		code.Code = describe(r, code.Occurrences[0].Service)
		report.SameCode = append(report.SameCode, code)
	}
	for rule, g := range byRule {
		g.total()
		if signal(rule) {
			report.Signals = append(report.Signals, *g)
		} else {
			report.SamePattern = append(report.SamePattern, *g)
		}
	}
	for _, groups := range [][]Group{report.SameCode, report.SamePattern, report.Signals} {
		slices.SortFunc(groups, compareGroups)
	}
	return report
}

// signal says whether a rule describes the process and not a place to fix.
func signal(rule finding.RuleID) bool {
	return rule == finding.RuleGCPressure || rule == finding.RuleCPUThrottled
}

// current keeps what is needed to count each CPU once, and returns how many
// occurrences it dropped.
//
// Inside one collection, a sample belongs to one finding of a rule at most. The
// store, however, keeps the last occurrence of every finding forever. When a
// deploy renames a function, its waste is there under both names. So, for each
// rule and service, only the occurrences of the newest collection with a finding
// count. When they come from a collection without a CPU profile, for example,
// this drops findings that still exist: the total can be too small, never doubled.
//
// Nothing here can tell that a service was fixed and has no finding anymore: the
// records do not say when a rule found nothing. NewAt does it, with the checks.
func current(records []store.Record) (kept []store.Record, dropped int) {
	unique, newest := latest(records)
	for _, r := range unique {
		all := len(r.Occurrences)
		r.Occurrences = slices.DeleteFunc(slices.Clone(r.Occurrences), func(o store.Occurrence) bool {
			return o.LastSeen.Before(newest[place{r.Rule, o.Finding.Service}])
		})
		dropped += all - len(r.Occurrences)
		if len(r.Occurrences) > 0 {
			kept = append(kept, r)
		}
	}
	return kept, dropped
}

type place struct {
	rule    finding.RuleID
	service string
}

// latest removes repeated records, because a finding that changed state during
// Load is there twice, and returns the newest finding of each rule and service.
func latest(records []store.Record) (unique map[string]store.Record, newest map[place]time.Time) {
	unique, newest = map[string]store.Record{}, map[place]time.Time{}
	for _, r := range records {
		unique[r.Fingerprint] = r
		for _, o := range r.Occurrences {
			p := place{r.Rule, o.Finding.Service}
			if o.LastSeen.After(newest[p]) {
				newest[p] = o.LastSeen
			}
		}
	}
	return unique, newest
}

func occurrence(r store.Record, o store.Occurrence) Occurrence {
	f := o.Finding
	out := Occurrence{
		Service: f.Service, Fingerprint: r.Fingerprint, Function: f.Function,
		Resource: f.Resource, Share: f.Share, Samples: f.Samples, LastSeen: o.LastSeen,
	}
	if cpuTime(r.Rule, f.Resource) && f.Cores > 0 && !math.IsInf(f.Cores, 0) {
		out.Cores = &f.Cores
	}
	return out
}

// cpuTime says whether the share is of CPU time. Periods of the CPU limit never
// are, whatever the finding says.
func cpuTime(rule finding.RuleID, r finding.Resource) bool {
	return r == finding.ResourceCPU && rule != finding.RuleCPUThrottled
}

// total orders the occurrences and adds them up. Adding in a fixed order also
// makes the rounding always the same.
func (g *Group) total() {
	slices.SortFunc(g.Occurrences, func(a, b Occurrence) int {
		return cmp.Or(
			cmp.Compare(value(b.Cores), value(a.Cores)),
			cmp.Compare(b.Share, a.Share),
			cmp.Compare(a.Service, b.Service),
			cmp.Compare(a.Fingerprint, b.Fingerprint),
		)
	})
	var places []string
	for _, o := range g.Occurrences {
		places = append(places, o.Fingerprint)
		g.Services = append(g.Services, o.Service)
		switch {
		case !cpuTime(g.Rule, o.Resource):
			g.NotCPU++
		case o.Cores == nil:
			g.UnknownCores++
		default:
			g.KnownCores += *o.Cores
		}
	}
	slices.Sort(places)
	g.Places = len(slices.Compact(places))
	slices.Sort(g.Services)
	g.Services = slices.Compact(g.Services)
}

func value(cores *float64) float64 {
	if cores == nil {
		return 0
	}
	return *cores
}

// describe takes the position from the occurrence of the given service.
func describe(r store.Record, service string) *Code {
	i := slices.IndexFunc(r.Occurrences, func(o store.Occurrence) bool { return o.Finding.Service == service })
	f := r.Occurrences[i].Finding
	return &Code{
		Fingerprint: r.Fingerprint, Module: f.Module, Function: f.Function,
		File: f.File, Line: f.Line, State: r.State,
	}
}

// compareGroups puts the most wasted cores first. Between equal ones, the group
// in more services comes first, and then the name decides.
func compareGroups(a, b Group) int {
	fingerprint := func(g Group) string {
		if g.Code == nil {
			return ""
		}
		return g.Code.Fingerprint
	}
	return cmp.Or(
		cmp.Compare(b.KnownCores, a.KnownCores),
		cmp.Compare(len(b.Services), len(a.Services)),
		cmp.Compare(a.Rule, b.Rule),
		cmp.Compare(fingerprint(a), fingerprint(b)),
	)
}
