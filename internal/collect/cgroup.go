package collect

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
)

const (
	metricPeriods   = "container_cpu_cfs_periods_total"
	metricThrottled = "container_cpu_cfs_throttled_periods_total"

	// maxLine is far above a line of cAdvisor, which has a few hundred bytes.
	maxLine = 64 << 10
	// maxContainers bounds what is kept from one node.
	maxContainers = 10_000
	// enoughPeriods is the least that makes a container comparable with the
	// others of its service. It is the default MinPeriods of the rule.
	enoughPeriods = 100
)

// KubeletOptions configures a KubeletMeter. Every limit must be positive.
type KubeletOptions struct {
	// TokenFile has the token of the service account. It is read in every
	// measurement, because Kubernetes rotates it.
	TokenFile string
	// CAFile has the certificates that sign the ones of the kubelets.
	CAFile string
	// InsecureSkipVerify accepts any certificate. Whoever can answer at the
	// address of a node then receives the token of the collector, which lists
	// pods, and can invent the metrics. It exists for clusters whose kubelets
	// have self-signed certificates, the default of kubeadm. Prefer
	// "serverTLSBootstrap: true" in the configuration of the kubelet.
	InsecureSkipVerify bool
	// Port of the kubelet.
	Port uint16
	// NodeTimeout bounds the reading of one node, and Timeout all of them.
	NodeTimeout, Timeout time.Duration
	// MaxBytes bounds the response of one node.
	MaxBytes int64
	// Concurrency is how many nodes are read at the same time.
	Concurrency int
}

// DefaultKubeletOptions returns the limits and the port used when none is
// chosen. The size is a bound for safety and was not measured in a large node.
func DefaultKubeletOptions() KubeletOptions {
	return KubeletOptions{
		Port: 10250, NodeTimeout: 10 * time.Second, Timeout: 30 * time.Second,
		MaxBytes: 64 << 20, Concurrency: 8,
	}
}

// KubeletMeter reads the counters of the CPU limit from the kubelets, which only
// needs "get" on "nodes/metrics". It compares each reading with the previous
// one, kept in memory, so the first measurement has no answer. Calls to Measure
// must not overlap.
type KubeletMeter struct {
	client  *http.Client
	options KubeletOptions
	last    map[containerKey]reading
}

// containerKey identifies one run of a container. A restart changes the id.
type containerKey struct {
	node                     netip.Addr
	namespace, pod, name, id string
}

type podKey struct{ namespace, name string }

type reading struct {
	periods, throttled int64
	// at is when the kubelet read the cgroup. When it does not say, stamped is
	// false and at is when we asked.
	at      time.Time
	stamped bool
}

// NewKubeletMeter returns a meter that goes straight to the nodes: no proxy, no
// redirect and no connection kept for later.
func NewKubeletMeter(o KubeletOptions) (*KubeletMeter, error) {
	if o.Port == 0 || o.NodeTimeout <= 0 || o.Timeout <= 0 || o.MaxBytes <= 0 || o.Concurrency <= 0 {
		return nil, errors.New("the port and the limits of the kubelet meter must be positive")
	}
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if o.InsecureSkipVerify {
		config.InsecureSkipVerify = true //nolint:gosec // an explicit option, with its risk in KubeletOptions
	} else {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("certificate authority of the kubelets: %w", err)
		}
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificate in %s", o.CAFile)
		}
	}
	return &KubeletMeter{
		options: o,
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:             nil, // not the one in the environment either
				TLSClientConfig:   config,
				DisableKeepAlives: true,
				// The size limit must see the bytes as they arrive.
				DisableCompression:     true,
				MaxResponseHeaderBytes: 16 << 10,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Measure implements Meter. A node that fails does not affect the others, and
// its containers are compared with the older reading next time.
func (m *KubeletMeter) Measure(ctx context.Context, targets []Target) (map[string]finding.Throttling, error) {
	ctx, cancel := context.WithTimeout(ctx, m.options.Timeout)
	defer cancel()
	nodes, services, errs := podsByNode(targets)
	var token string
	if len(nodes) > 0 {
		var err error
		if token, err = m.token(); err != nil {
			return nil, errors.Join(append(errs, err)...)
		}
	}

	type answer struct {
		readings map[containerKey]reading
		err      error
	}
	addresses := slices.SortedFunc(maps.Keys(nodes), netip.Addr.Compare)
	answers := make([]answer, len(addresses))
	slots := make(chan struct{}, m.options.Concurrency)
	var wg sync.WaitGroup
	for i, node := range addresses {
		wg.Go(func() {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				answers[i].err = ctx.Err()
				return
			}
			answers[i].readings, answers[i].err = m.read(ctx, node, token, nodes[node])
		})
	}
	wg.Wait()

	// Only what is seen now is kept, so containers that are gone are forgotten.
	current := map[containerKey]reading{}
	best := map[string]finding.Throttling{}
	for i, node := range addresses {
		if err := answers[i].err; err != nil {
			errs = append(errs, fmt.Errorf("kubelet of node %s: %w", node, err))
			for key, old := range m.last {
				if key.node == node && nodes[node][podKey{key.namespace, key.pod}] {
					current[key] = old
				}
			}
			continue
		}
		for key, now := range answers[i].readings {
			current[key] = now
			old, known := m.last[key]
			if !known {
				continue
			}
			if !newer(old, now) {
				current[key] = old
				continue
			}
			t, ok := between(old, now)
			if !ok {
				continue
			}
			t.Pod, t.Container = key.pod, key.name
			service := services[podKey{key.namespace, key.pod}]
			if other, exists := best[service]; !exists || compare(t, other) > 0 {
				best[service] = t
			}
		}
	}
	m.last = current
	return best, errors.Join(errs...)
}

// podsByNode groups the pods by the address of their node. A pod whose node has
// no usable address is an error, and is left out.
func podsByNode(targets []Target) (map[netip.Addr]map[podKey]bool, map[podKey]string, []error) {
	nodes := map[netip.Addr]map[podKey]bool{}
	services := map[podKey]string{}
	var errs []error
	for _, target := range targets {
		for _, pod := range target.Pods {
			ip, err := netip.ParseAddr(pod.NodeIP)
			if err != nil || !usable(ip) {
				errs = append(errs, fmt.Errorf("pod %s/%s: unusable node address %q", pod.Namespace, pod.Name, pod.NodeIP))
				continue
			}
			ip = ip.Unmap()
			key := podKey{pod.Namespace, pod.Name}
			if nodes[ip] == nil {
				nodes[ip] = map[podKey]bool{}
			}
			nodes[ip][key] = true
			services[key] = target.Service
		}
	}
	return nodes, services, errs
}

// newer says whether now is another reading of the cgroup. The kubelet reads it
// every several seconds, and repeats the last answer until then.
func newer(old, now reading) bool {
	if old.stamped && now.stamped {
		return now.at.After(old.at)
	}
	// Without a time, equal counters may be a repeated answer.
	return now.at.After(old.at) && (now.periods != old.periods || now.throttled != old.throttled)
}

// between returns the difference, unless a counter went back or the numbers make
// no sense together.
func between(old, now reading) (finding.Throttling, bool) {
	t := finding.Throttling{
		Periods: now.periods - old.periods, Throttled: now.throttled - old.throttled, Window: now.at.Sub(old.at),
	}
	return t, t.Throttled >= 0 && t.Periods >= t.Throttled
}

// compare orders two containers of a service by how throttled they are. One with
// few periods, such as an idle sidecar, never hides one with enough of them.
func compare(a, b finding.Throttling) int {
	enoughA, enoughB := a.Periods >= enoughPeriods, b.Periods >= enoughPeriods
	switch {
	case enoughA && !enoughB:
		return 1
	case enoughB && !enoughA:
		return -1
	case !enoughA:
		return cmp.Or(cmp.Compare(a.Periods, b.Periods), byName(a, b))
	}
	share := func(t finding.Throttling) float64 { return float64(t.Throttled) / float64(t.Periods) }
	return cmp.Or(cmp.Compare(share(a), share(b)), cmp.Compare(a.Periods, b.Periods), byName(a, b))
}

// byName makes the choice between equal containers repeatable.
func byName(a, b finding.Throttling) int {
	return cmp.Or(strings.Compare(b.Pod, a.Pod), strings.Compare(b.Container, a.Container))
}

func (m *KubeletMeter) token() (string, error) {
	data, err := os.ReadFile(m.options.TokenFile)
	if err != nil {
		return "", fmt.Errorf("service account token: %w", err)
	}
	token := string(bytes.TrimSpace(data))
	if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errors.New("service account token: the file has no valid token")
	}
	return token, nil
}

// read returns the counters of the containers of the given pods in one node.
func (m *KubeletMeter) read(ctx context.Context, node netip.Addr, token string, pods map[podKey]bool) (map[containerKey]reading, error) {
	ctx, cancel := context.WithTimeout(ctx, m.options.NodeTimeout)
	defer cancel()
	address := net.JoinHostPort(node.String(), strconv.Itoa(int(m.options.Port)))
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+address+"/metrics/cadvisor", nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "text/plain;version=0.0.4")
	request.Header.Set("User-Agent", "brasa-collector")
	asked := time.Now()
	response, err := m.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		// The body is left out: it would go to the log.
		return nil, fmt.Errorf("status %d", response.StatusCode)
	}
	limited := &io.LimitedReader{R: response.Body, N: m.options.MaxBytes + 1}
	readings, err := parseCounters(limited, node, pods, asked)
	if limited.N <= 0 {
		return nil, fmt.Errorf("more than %d bytes of metrics", m.options.MaxBytes)
	}
	return readings, err
}

// parseCounters reads the two metrics from the Prometheus text format and skips
// everything else. The kubelet only has them for cgroups with a CPU limit. A
// container that has one without the other is left out.
func parseCounters(r io.Reader, node netip.Addr, pods map[podKey]bool, asked time.Time) (map[containerKey]reading, error) {
	type counters struct{ periods, throttled *sample }
	found := map[containerKey]counters{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, maxLine)
	for scanner.Scan() {
		line := scanner.Text()
		name, _, _ := strings.Cut(line, "{")
		if name != metricPeriods && name != metricThrottled {
			continue
		}
		labels, s, err := parseSample(line[len(name):])
		if err != nil {
			return nil, fmt.Errorf("metric %s: %w", name, err)
		}
		// Without a container, it is the cgroup of the whole pod or of the node.
		container := labels["container"]
		if container == "" || container == "POD" || !pods[podKey{labels["namespace"], labels["pod"]}] {
			continue
		}
		key := containerKey{node, labels["namespace"], labels["pod"], container, labels["id"]}
		c := found[key]
		if name == metricPeriods {
			c.periods = &s
		} else {
			c.throttled = &s
		}
		found[key] = c
		if len(found) > maxContainers {
			return nil, fmt.Errorf("more than %d containers", maxContainers)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read metrics: %w", err)
	}
	readings := map[containerKey]reading{}
	for key, c := range found {
		// Both come from the same reading of the cgroup, so their times are equal.
		if c.periods == nil || c.throttled == nil || c.periods.millis != c.throttled.millis {
			continue
		}
		now := reading{periods: c.periods.value, throttled: c.throttled.value, at: asked}
		if c.periods.millis > 0 {
			now.at, now.stamped = time.UnixMilli(c.periods.millis), true
		}
		readings[key] = now
	}
	return readings, nil
}

type sample struct {
	value int64
	// millis is the Unix time of the sample, 0 when it is not there.
	millis int64
}

var errMalformed = errors.New("malformed line")

// parseSample reads `{name="value",...} value [milliseconds]`. Its errors do not
// quote the line, which goes to the log.
func parseSample(s string) (map[string]string, sample, error) {
	labels := map[string]string{}
	s = strings.TrimPrefix(s, "{")
	for !strings.HasPrefix(s, "}") {
		name, rest, ok := strings.Cut(s, `="`)
		if !ok {
			return nil, sample{}, errMalformed
		}
		value, rest, ok := cutQuoted(rest)
		if !ok {
			return nil, sample{}, errMalformed
		}
		labels[strings.TrimSpace(name)] = value
		s = strings.TrimPrefix(rest, ",")
	}
	fields := strings.Fields(s[1:])
	if len(fields) == 0 || len(fields) > 2 {
		return nil, sample{}, errMalformed
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	// Above 2^53 a float skips integers, so a difference would be wrong.
	if err != nil || math.IsNaN(value) || value < 0 || value > 1<<53 {
		return nil, sample{}, errMalformed
	}
	out := sample{value: int64(value)}
	if len(fields) == 2 {
		if out.millis, err = strconv.ParseInt(fields[1], 10, 64); err != nil || out.millis <= 0 {
			return nil, sample{}, errMalformed
		}
	}
	return labels, out, nil
}

// cutQuoted returns the text before the closing quote, without escapes, and what
// comes after it.
func cutQuoted(s string) (value, rest string, ok bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), s[i+1:], true
		case '\\':
			i++
			if i == len(s) {
				return "", "", false
			}
			if s[i] == 'n' {
				b.WriteByte('\n')
			} else {
				b.WriteByte(s[i])
			}
		default:
			b.WriteByte(s[i])
		}
	}
	return "", "", false
}
