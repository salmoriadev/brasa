package collect

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/rules"
)

const (
	nodeA = "192.0.2.1"
	nodeB = "192.0.2.2"
	// secret stands for the token, which must not be seen anywhere.
	secret = "token-that-must-not-leak"
)

// authority signs the certificates of the fake kubelets.
type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newAuthority(t *testing.T) authority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, IsCA: true, BasicConstraintsValid: true,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return authority{cert, key}
}

func (a authority) file(t *testing.T) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "ca.crt")
	if err := os.WriteFile(name, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: a.cert.Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func (a authority) sign(t *testing.T, ip string, end time.Time) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: end,
		IPAddresses: []net.IP{net.ParseIP(ip)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, a.cert, &key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// kubelets is a set of fake nodes. The meter connects to their real addresses,
// and the test sends each connection to a local server.
type kubelets struct {
	t     *testing.T
	ca    authority
	meter *KubeletMeter

	mu     sync.Mutex
	local  map[string]string
	dialed []string
}

func newKubelets(t *testing.T, change func(*KubeletOptions)) *kubelets {
	t.Helper()
	k := &kubelets{t: t, ca: newAuthority(t), local: map[string]string{}}
	options := DefaultKubeletOptions()
	options.CAFile = k.ca.file(t)
	options.TokenFile = filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(options.TokenFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(&options)
	}
	meter, err := NewKubeletMeter(options)
	if err != nil {
		t.Fatal(err)
	}
	meter.client.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		k.mu.Lock()
		k.dialed = append(k.dialed, address)
		local := k.local[address]
		k.mu.Unlock()
		if local == "" {
			return nil, fmt.Errorf("nothing at %s", address)
		}
		return new(net.Dialer).DialContext(ctx, network, local)
	}
	k.meter = meter
	return k
}

// serve starts a node with the given certificate.
func (k *kubelets) serve(ip string, cert tls.Certificate, handler http.HandlerFunc) {
	k.t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	k.t.Cleanup(server.Close)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.local[net.JoinHostPort(ip, "10250")] = server.Listener.Addr().String()
}

// node starts a healthy node, and returns the text it answers with.
func (k *kubelets) node(ip string) *atomic.Value {
	k.t.Helper()
	body := &atomic.Value{}
	body.Store("")
	k.serve(ip, k.ca.sign(k.t, ip, time.Now().Add(time.Hour)), func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/metrics/cadvisor" || r.Header.Get("Authorization") != "Bearer "+secret {
			k.t.Errorf("request %s %s", r.Method, r.URL)
		}
		_, _ = io.WriteString(w, body.Load().(string))
	})
	return body
}

// measure fails the test if the token is in the error.
func (k *kubelets) measure(targets ...Target) (map[string]finding.Throttling, error) {
	k.t.Helper()
	got, err := k.meter.Measure(k.t.Context(), targets)
	if err != nil && strings.Contains(err.Error(), secret) {
		k.t.Errorf("the token is in the error: %v", err)
	}
	return got, err
}

func (k *kubelets) expect(want map[string]finding.Throttling, targets ...Target) {
	k.t.Helper()
	got, err := k.measure(targets...)
	if err != nil {
		k.t.Fatal(err)
	}
	if len(got) != len(want) || len(want) > 0 && !reflect.DeepEqual(got, want) {
		k.t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func cart(pods ...Pod) Target { return Target{Service: "shop/cart", Pods: pods} }

func podIn(node, name string) Pod { return Pod{Namespace: "shop", Name: name, NodeIP: node} }

// metrics writes the two counters of a container as cAdvisor does.
func metrics(pod, container, id string, periods, throttled, seconds int64) string {
	labels := fmt.Sprintf(`{container="%s",id="/kubepods/%s",image="registry/app:1",name="%s",namespace="shop",pod="%s"}`, container, id, id, pod)
	at := ""
	if seconds > 0 {
		at = fmt.Sprintf(" %d", (1_800_000_000+seconds)*1000)
	}
	return fmt.Sprintf("# TYPE %[1]s counter\n%[1]s%[3]s %[4]d%[6]s\n# TYPE %[2]s counter\n%[2]s%[3]s %[5]d%[6]s\n",
		metricPeriods, metricThrottled, labels, periods, throttled, at)
}

func throttling(pod, container string, periods, throttled, seconds int64) map[string]finding.Throttling {
	return map[string]finding.Throttling{"shop/cart": {
		Pod: pod, Container: container, Periods: periods, Throttled: throttled, Window: time.Duration(seconds) * time.Second,
	}}
}

func TestMeterComparesTwoReadings(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, nil)
	body := k.node(nodeA)
	target := cart(podIn(nodeA, "cart-1"))

	body.Store(metrics("cart-1", "app", "x", 1000, 400, 10))
	k.expect(nil, target) // nothing to compare with
	body.Store(metrics("cart-1", "app", "x", 1300, 600, 70))
	k.expect(throttling("cart-1", "app", 300, 200, 60), target)
	// The kubelet repeats its last reading. The next one counts from it.
	k.expect(nil, target)
	body.Store(metrics("cart-1", "app", "x", 1400, 601, 100))
	k.expect(throttling("cart-1", "app", 100, 1, 30), target)
	// It was idle: that is a measurement too, and the rule says it is too little.
	body.Store(metrics("cart-1", "app", "x", 1400, 601, 130))
	k.expect(throttling("cart-1", "app", 0, 0, 30), target)
	if len(k.dialed) != 5 {
		t.Errorf("%d connections for 5 measurements", len(k.dialed))
	}
}

func TestMeterWithoutTimestamps(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, nil)
	body := k.node(nodeA)
	target := cart(podIn(nodeA, "cart-1"))
	body.Store(metrics("cart-1", "app", "x", 1000, 400, 0))
	k.expect(nil, target)
	k.expect(nil, target) // equal counters may be a repeated answer
	body.Store(metrics("cart-1", "app", "x", 1300, 600, 0))
	got, err := k.measure(target)
	if c := got["shop/cart"]; err != nil || c.Periods != 300 || c.Throttled != 200 || c.Window <= 0 || c.Window > time.Minute {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestMeterStartsAgainAfterAReset(t *testing.T) {
	t.Parallel()
	for name, after := range map[string]string{
		"both counters":     metrics("cart-1", "app", "x", 50, 10, 70),
		"only throttled":    metrics("cart-1", "app", "x", 1200, 10, 70),
		"container restart": metrics("cart-1", "app", "y", 1300, 500, 70),
		"impossible growth": metrics("cart-1", "app", "x", 1010, 900, 70),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newKubelets(t, nil)
			body := k.node(nodeA)
			target := cart(podIn(nodeA, "cart-1"))
			body.Store(metrics("cart-1", "app", "x", 1000, 400, 10))
			k.expect(nil, target)
			body.Store(after)
			k.expect(nil, target)
			if len(k.meter.last) != 1 {
				t.Errorf("remembers %+v", k.meter.last)
			}
			// The new reading is the base of the next one.
			body.Store(metrics("cart-1", "app", "x", 2500, 1000, 130) + metrics("cart-1", "app", "y", 2500, 1000, 130))
			if got, err := k.measure(target); err != nil || got["shop/cart"].Window != time.Minute {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
}

func TestMeterWithoutAnswer(t *testing.T) {
	t.Parallel()
	whole := metrics("cart-1", "app", "x", 1000, 400, 10)
	for name, body := range map[string]string{
		"no metrics":          "",
		"no limit":            "container_cpu_usage_seconds_total{container=\"app\",namespace=\"shop\",pod=\"cart-1\"} 5 1800000000000\n",
		"only periods":        whole[:strings.Index(whole, "# TYPE "+metricThrottled)],
		"the whole pod":       metrics("cart-1", "", "x", 1000, 400, 10),
		"the pause container": metrics("cart-1", "POD", "x", 1000, 400, 10),
		"another pod":         metrics("other", "app", "x", 1000, 400, 10),
		"another namespace":   strings.ReplaceAll(whole, `"shop"`, `"pay"`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newKubelets(t, nil)
			k.node(nodeA).Store(body)
			k.expect(nil, cart(podIn(nodeA, "cart-1")))
			if len(k.meter.last) != 0 {
				t.Errorf("remembers %+v", k.meter.last)
			}
		})
	}
	k := newKubelets(t, nil)
	k.expect(nil)
	k.expect(nil, cart())
	if len(k.dialed) != 0 {
		t.Errorf("connected to %v without pods", k.dialed)
	}
}

func TestMeterForgetsWhatDisappeared(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, nil)
	body := k.node(nodeA)
	one, two := podIn(nodeA, "cart-1"), podIn(nodeA, "cart-2")
	body.Store(metrics("cart-1", "app", "x", 1000, 400, 10) + metrics("cart-2", "app", "y", 1000, 400, 10))
	k.expect(nil, cart(one, two))
	if len(k.meter.last) != 2 {
		t.Fatalf("remembers %+v", k.meter.last)
	}
	// The pod left the targets, and then the container left the node.
	k.expect(nil, cart(one))
	if len(k.meter.last) != 1 {
		t.Errorf("remembers %+v", k.meter.last)
	}
	body.Store("")
	k.expect(nil, cart(one))
	if len(k.meter.last) != 0 {
		t.Errorf("remembers %+v", k.meter.last)
	}
	// A pod that comes back starts again.
	body.Store(metrics("cart-1", "app", "x", 1300, 600, 70))
	k.expect(nil, cart(one))
}

func TestMeterChoosesTheMostThrottledContainer(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, nil)
	a, b := k.node(nodeA), k.node(nodeB)
	target := cart(podIn(nodeA, "cart-1"), podIn(nodeB, "cart-2"))
	quiet := Target{Service: "shop/quiet", Pods: []Pod{podIn(nodeA, "quiet-1")}}
	at := func(seconds, app, sidecar, second, idle int64) {
		a.Store(metrics("cart-1", "app", "x", seconds*10, app, seconds) + metrics("cart-1", "sidecar", "s", sidecar, sidecar, seconds) +
			metrics("quiet-1", "app", "q", idle, 0, seconds))
		b.Store(metrics("cart-2", "app", "y", seconds*10, second, seconds))
	}
	at(10, 0, 0, 0, 0)
	k.expect(nil, target, quiet)
	// The sidecar was held in all of its 5 periods, which are too few to win.
	at(70, 100, 5, 300, 200)
	want := throttling("cart-2", "app", 600, 300, 60)
	want["shop/quiet"] = finding.Throttling{Pod: "quiet-1", Container: "app", Periods: 200, Window: time.Minute}
	k.expect(want, target, quiet)
	// Now it has enough of them.
	at(130, 200, 405, 600, 400)
	want = throttling("cart-1", "sidecar", 400, 400, 60)
	want["shop/quiet"] = finding.Throttling{Pod: "quiet-1", Container: "app", Periods: 200, Window: time.Minute}
	k.expect(want, target, quiet)

	if rules.DefaultThresholds().MinPeriods != enoughPeriods {
		t.Error("the meter and the rule disagree on how many periods are enough")
	}
}

// A node that fails must not affect the others, whatever the failure is.
func TestMeterIsolatesABadNode(t *testing.T) {
	t.Parallel()
	good := func(k *kubelets) tls.Certificate { return k.ca.sign(k.t, nodeB, time.Now().Add(time.Hour)) }
	write := func(text string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, text) }
	}
	line := func(rest string) http.HandlerFunc { return write(metricPeriods + rest + "\n") }
	big := metrics("cart-2", "app", "y", 9000, 9000, 70) + strings.Repeat("# padding\n", 20_000)
	cases := map[string]struct {
		cert    func(*kubelets) tls.Certificate
		handler http.HandlerFunc
		want    string
	}{
		"slow":      {good, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, "deadline"},
		"oversized": {good, write(big), "more than"},
		"cut": {good, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "5000")
			_, _ = io.WriteString(w, metrics("cart-2", "app", "y", 9000, 9000, 70))
		}, "unexpected EOF"},
		"long line": {good, write("# " + strings.Repeat("x", maxLine)), "token too long"},
		"forbidden": {good, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, r.Header.Get("Authorization"), http.StatusForbidden)
		}, "status 403"},
		"redirect": {good, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://"+nodeA+":10250/metrics/cadvisor", http.StatusTemporaryRedirect)
		}, "status 307"},
		"not a number": {good, line(`{container="app",namespace="shop",pod="cart-2"} many`), "malformed"},
		"negative":     {good, line(`{container="app",namespace="shop",pod="cart-2"} -1`), "malformed"},
		"infinite":     {good, line(`{container="app",namespace="shop",pod="cart-2"} +Inf`), "malformed"},
		"open quote":   {good, line(`{container="app`), "malformed"},
		"no value":     {good, line(`{container="app"}`), "malformed"},
		"bad time":     {good, line(`{container="app"} 1 yesterday`), "malformed"},
		"other CA": {func(k *kubelets) tls.Certificate {
			return newAuthority(k.t).sign(k.t, nodeB, time.Now().Add(time.Hour))
		}, nil, "certificate"},
		"other address":  {func(k *kubelets) tls.Certificate { return k.ca.sign(k.t, nodeA, time.Now().Add(time.Hour)) }, nil, "certificate"},
		"expired":        {func(k *kubelets) tls.Certificate { return k.ca.sign(k.t, nodeB, time.Now().Add(-time.Hour)) }, nil, "certificate"},
		"does not exist": {nil, nil, "nothing at"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := newKubelets(t, func(o *KubeletOptions) { o.NodeTimeout, o.MaxBytes = 2*time.Second, 100_000 })
			body := k.node(nodeA)
			target := cart(podIn(nodeA, "cart-1"), podIn(nodeB, "cart-2"))
			if c.cert != nil {
				handler := c.handler
				if handler == nil {
					handler = func(http.ResponseWriter, *http.Request) {
						t.Error("the token was sent to a server with a bad certificate")
					}
				}
				k.serve(nodeB, c.cert(k), handler)
			}
			body.Store(metrics("cart-1", "app", "x", 1000, 400, 10))
			for range 2 {
				got, err := k.measure(target)
				if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), nodeB) || strings.Contains(err.Error(), nodeA+":") {
					t.Fatalf("error %v, want one about %s with %q", err, nodeB, c.want)
				}
				if body.Load() != "" && len(got) > 0 && !reflect.DeepEqual(got, throttling("cart-1", "app", 300, 200, 60)) {
					t.Errorf("got %+v", got)
				}
				body.Store(metrics("cart-1", "app", "x", 1300, 600, 70))
			}
			if len(k.meter.last) != 1 {
				t.Errorf("remembers %+v", k.meter.last)
			}
		})
	}
}

func TestMeterKeepsTheReadingOfANodeThatFailedOnce(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, nil)
	var fail atomic.Bool
	body := metrics("cart-1", "app", "x", 1000, 400, 10)
	k.serve(nodeA, k.ca.sign(t, nodeA, time.Now().Add(time.Hour)), func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, body)
	})
	target := cart(podIn(nodeA, "cart-1"))
	k.expect(nil, target)
	fail.Store(true)
	if got, err := k.measure(target); err == nil || len(got) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
	fail.Store(false)
	body = metrics("cart-1", "app", "x", 1600, 700, 130)
	k.expect(throttling("cart-1", "app", 600, 300, 120), target)
	// But not when the pod is gone too.
	fail.Store(true)
	if _, err := k.measure(cart(podIn(nodeA, "cart-9"))); err == nil || len(k.meter.last) != 0 {
		t.Errorf("remembers %+v, error %v", k.meter.last, err)
	}
}

// The token only goes to what the status of a pod gives as the address of a node.
func TestMeterRefusesBadNodeAddresses(t *testing.T) {
	t.Parallel()
	for _, address := range []string{"", "evil.example", "127.0.0.1", "::ffff:127.0.0.1", "169.254.169.254", "0.0.0.0", "fe80::1%eth0", "192.0.2.1:80", "192.0.2.1@evil"} {
		k := newKubelets(t, nil)
		target := cart(podIn(address, "cart-1"))
		target.BaseURL = "http://192.0.2.66:6060/debug/pprof" // it comes from annotations
		if _, err := k.measure(target); err == nil || len(k.dialed) != 0 {
			t.Errorf("address %q: error %v, connected to %v", address, err, k.dialed)
		}
	}
}

func TestMeterTimeLimitCoversEveryNode(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, func(o *KubeletOptions) {
		o.NodeTimeout, o.Timeout, o.Concurrency = time.Minute, 500*time.Millisecond, 1
	})
	var running, highest atomic.Int64
	var pods []Pod
	for i := range 5 {
		ip := fmt.Sprintf("192.0.2.%d", 10+i)
		k.serve(ip, k.ca.sign(t, ip, time.Now().Add(time.Hour)), func(_ http.ResponseWriter, r *http.Request) {
			highest.Store(max(highest.Load(), running.Add(1)))
			defer running.Add(-1)
			<-r.Context().Done()
		})
		pods = append(pods, podIn(ip, fmt.Sprint(i)))
	}
	start := time.Now()
	_, err := k.measure(cart(pods...))
	if err == nil || strings.Count(err.Error(), "kubelet of node") != 5 {
		t.Errorf("error %v", err)
	}
	if took := time.Since(start); took > 10*time.Second || highest.Load() > 1 {
		t.Errorf("took %s, %d at the same time", took, highest.Load())
	}
}

func TestMeterAcceptsAnyCertificateOnlyWhenTold(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, func(o *KubeletOptions) { o.InsecureSkipVerify, o.CAFile = true, "" })
	k.serve(nodeA, newAuthority(t).sign(t, nodeB, time.Now().Add(time.Hour)), func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, metrics("cart-1", "app", "x", 1000, 400, 10))
	})
	k.expect(nil, cart(podIn(nodeA, "cart-1")))
	if len(k.meter.last) != 1 {
		t.Error("nothing was read")
	}
	if DefaultKubeletOptions().InsecureSkipVerify {
		t.Error("the default accepts any certificate")
	}
}

func TestMeterReadsTheTokenEveryTime(t *testing.T) {
	t.Parallel()
	k := newKubelets(t, nil)
	var seen []string
	k.serve(nodeA, k.ca.sign(t, nodeA, time.Now().Add(time.Hour)), func(_ http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
	})
	target := cart(podIn(nodeA, "cart-1"))
	k.expect(nil, target)
	file := k.meter.options.TokenFile
	write := func(token string) {
		if err := os.WriteFile(file, []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("rotated")
	k.expect(nil, target)
	if want := []string{"Bearer " + secret, "Bearer rotated"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("tokens %q", seen)
	}
	for _, bad := range []string{"", secret + "\nX-Other: 1", secret + "\x00"} {
		write(bad)
		if _, err := k.measure(target); err == nil {
			t.Errorf("the token %q was accepted", bad)
		}
	}
	if len(seen) != 2 {
		t.Error("a request was made without a valid token")
	}
}

func TestMeterOptions(t *testing.T) {
	t.Parallel()
	ca := newAuthority(t).file(t)
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*KubeletOptions){
		"no port":        func(o *KubeletOptions) { o.Port = 0 },
		"no time":        func(o *KubeletOptions) { o.Timeout = 0 },
		"no node time":   func(o *KubeletOptions) { o.NodeTimeout = 0 },
		"no size":        func(o *KubeletOptions) { o.MaxBytes = 0 },
		"no concurrency": func(o *KubeletOptions) { o.Concurrency = 0 },
		"no CA":          func(o *KubeletOptions) { o.CAFile = "" },
		"empty CA":       func(o *KubeletOptions) { o.CAFile = empty },
	} {
		options := DefaultKubeletOptions()
		options.CAFile = ca
		change(&options)
		if _, err := NewKubeletMeter(options); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	options := DefaultKubeletOptions()
	options.CAFile = ca
	m, err := NewKubeletMeter(options)
	if err != nil {
		t.Fatal(err)
	}
	if m.client.Transport.(*http.Transport).Proxy != nil {
		t.Error("the token could go through a proxy")
	}
}

func FuzzParseCounters(f *testing.F) {
	f.Add(metrics("cart-1", "app", "x", 1000, 400, 10))
	f.Add(metricPeriods + `{container="a\"b\\\n",pod="cart-1",namespace="shop"} 1.5e+06`)
	f.Add(metricPeriods + `{} 1`)
	pods := map[podKey]bool{{"shop", "cart-1"}: true}
	f.Fuzz(func(t *testing.T, text string) {
		readings, err := parseCounters(strings.NewReader(text), netip.MustParseAddr(nodeA), pods, time.Now())
		if err != nil && len(readings) > 0 {
			t.Error("readings together with an error")
		}
		for key, r := range readings {
			if key.name == "" || key.pod != "cart-1" || r.periods < 0 || r.throttled < 0 {
				t.Errorf("reading %+v of %+v", r, key)
			}
		}
	})
}
