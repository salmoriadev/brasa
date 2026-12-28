package collect

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func newPod(namespace, name, service, ip string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace, Name: name,
			Labels:      map[string]string{"app.kubernetes.io/name": service},
			Annotations: map[string]string{AnnotationEnabled: "true"},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning, PodIP: ip, HostIP: "192.168.0.1",
			Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
		},
	}
}

func discoverer(pods ...runtime.Object) *PodDiscoverer {
	return &PodDiscoverer{Client: fake.NewClientset(pods...), Log: slog.New(slog.DiscardHandler)}
}

func TestDiscoverReadsTheAnnotations(t *testing.T) {
	custom := newPod("shop", "cart-1", "cart", "10.0.0.2")
	maps.Copy(custom.Annotations, map[string]string{
		AnnotationPort: "7070", AnnotationPath: "/internal/pprof/", AnnotationModule: "example.com/shop/cart",
	})
	v6 := newPod("other", "cart-1", "ignored", "fd00::7")
	v6.Labels = map[string]string{"app": "cart"}
	off := newPod("shop", "off-1", "off", "10.0.0.9")
	off.Annotations = nil

	got, err := discoverer(custom, v6, off).Discover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Target{
		{Service: "other/cart", Namespace: "other", Pod: "cart-1", BaseURL: "http://[fd00::7]:6060/debug/pprof",
			Pods: []Pod{{Namespace: "other", Name: "cart-1", NodeIP: "192.168.0.1"}}},
		{Service: "shop/cart", Namespace: "shop", Pod: "cart-1", Module: "example.com/shop/cart",
			BaseURL: "http://10.0.0.2:7070/internal/pprof",
			Pods:    []Pod{{Namespace: "shop", Name: "cart-1", NodeIP: "192.168.0.1"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestDiscoverChoosesEveryReadyPodSometimes(t *testing.T) {
	pending := newPod("shop", "pending", "cart", "10.0.0.3")
	pending.Status.Phase = corev1.PodPending
	unready := newPod("shop", "unready", "cart", "10.0.0.4")
	unready.Status.Conditions[0].Status = corev1.ConditionFalse
	leaving := newPod("shop", "leaving", "cart", "10.0.0.5")
	leaving.DeletionTimestamp = &metav1.Time{}
	leaving.Finalizers = []string{"test/keep"}
	other := newPod("shop", "b", "cart", "10.0.0.2")
	other.Status.HostIP = "192.168.0.2"
	d := discoverer(newPod("shop", "a", "cart", "10.0.0.1"), other, pending, unready, leaving)

	seen := map[string]int{}
	for range 200 {
		targets, err := d.Discover(t.Context())
		if err != nil || len(targets) != 1 {
			t.Fatalf("targets %+v, error %v", targets, err)
		}
		seen[targets[0].Pod]++
		// Whoever is chosen, every ready pod is listed with its own node.
		want := []Pod{{"shop", "a", "192.168.0.1"}, {"shop", "b", "192.168.0.2"}}
		if !reflect.DeepEqual(targets[0].Pods, want) {
			t.Fatalf("pods %+v", targets[0].Pods)
		}
	}
	// Each has a probability of 1/2, so fewer than 50 in 200 does not happen by chance.
	if len(seen) != 2 || seen["a"] < 50 || seen["b"] < 50 {
		t.Errorf("choices: %v", seen)
	}
}

func TestDiscoverRefusesHostilePods(t *testing.T) {
	annotate := func(name, value string) func(*corev1.Pod) {
		return func(p *corev1.Pod) { p.Annotations[name] = value }
	}
	address := func(ip string) func(*corev1.Pod) { return func(p *corev1.Pod) { p.Status.PodIP = ip } }
	cases := map[string]func(*corev1.Pod){
		"port zero":            annotate(AnnotationPort, "0"),
		"port too high":        annotate(AnnotationPort, "65536"),
		"port negative":        annotate(AnnotationPort, "-1"),
		"port empty":           annotate(AnnotationPort, ""),
		"port with host":       annotate(AnnotationPort, "80@evil.example:80"),
		"port with path":       annotate(AnnotationPort, "80/x"),
		"path relative":        annotate(AnnotationPath, "debug/pprof"),
		"path empty":           annotate(AnnotationPath, ""),
		"path another host":    annotate(AnnotationPath, "//evil.example/pprof"),
		"path full address":    annotate(AnnotationPath, "http://evil.example/"),
		"path user info":       annotate(AnnotationPath, "@evil.example/pprof"),
		"path parent":          annotate(AnnotationPath, "/debug/../admin"),
		"path escaped":         annotate(AnnotationPath, "/debug/%2e%2e/admin"),
		"path query":           annotate(AnnotationPath, "/debug/pprof?seconds=9999&x="),
		"path fragment":        annotate(AnnotationPath, "/debug/pprof#"),
		"path new line":        annotate(AnnotationPath, "/debug/pprof\r\nHost: evil"),
		"path last new line":   annotate(AnnotationPath, "/debug/pprof\n"),
		"path too long":        annotate(AnnotationPath, "/"+strings.Repeat("a", 300)),
		"module with spaces":   annotate(AnnotationModule, "example.com/a b"),
		"module with new line": annotate(AnnotationModule, "example.com/a\nlevel=ERROR"),
		"module parent":        annotate(AnnotationModule, "example.com/../b"),
		"module too long":      annotate(AnnotationModule, strings.Repeat("a", 300)),
		"host network":         func(p *corev1.Pod) { p.Spec.HostNetwork = true },
		"no service name":      func(p *corev1.Pod) { p.Labels = nil },
		"no address":           address(""),
		"address is a name":    address("evil.example"),
		"address loopback":     address("127.0.0.1"),
		"address mapped":       address("::ffff:127.0.0.1"),
		"address metadata":     address("169.254.169.254"),
		"address with zone":    address("fe80::1%eth0"),
		"address unspecified":  address("0.0.0.0"),
		"enabled but not true": annotate(AnnotationEnabled, "yes"),
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			hostile := newPod("shop", "hostile", "cart", "10.0.0.1")
			change(hostile)
			// The healthy replica of the same service must still be collected.
			got, err := discoverer(hostile, newPod("shop", "good", "cart", "10.0.0.2")).Discover(t.Context())
			if err != nil || len(got) != 1 || got[0].Pod != "good" {
				t.Errorf("targets %+v, error %v", got, err)
			}
		})
	}
}

func TestDiscoverReadsEveryPage(t *testing.T) {
	client := fake.NewClientset()
	client.PrependReactor("list", "pods", func(action clienttesting.Action) (bool, runtime.Object, error) {
		options := action.(clienttesting.ListActionImpl).ListOptions
		if options.Limit != pageSize {
			t.Errorf("limit %d", options.Limit)
		}
		if options.Continue == "" {
			return true, &corev1.PodList{ListMeta: metav1.ListMeta{Continue: "next"}, Items: []corev1.Pod{*newPod("a", "1", "one", "10.0.0.1")}}, nil
		}
		return true, &corev1.PodList{Items: []corev1.Pod{*newPod("a", "2", "two", "10.0.0.2")}}, nil
	})
	got, err := (&PodDiscoverer{Client: client, Log: slog.New(slog.DiscardHandler)}).Discover(t.Context())
	if err != nil || len(got) != 2 {
		t.Errorf("targets %+v, error %v", got, err)
	}
}

func TestDiscoverKeepsTheOtherNamespaces(t *testing.T) {
	client := fake.NewClientset(newPod("good", "1", "one", "10.0.0.1"), newPod("unlisted", "1", "one", "10.0.0.2"))
	denied := errors.New("denied")
	client.PrependReactor("list", "pods", func(action clienttesting.Action) (bool, runtime.Object, error) {
		return action.GetNamespace() == "bad", nil, denied
	})
	d := &PodDiscoverer{Client: client, Namespaces: []string{"bad", "good"}, Log: slog.New(slog.DiscardHandler)}
	got, err := d.Discover(context.Background())
	if !errors.Is(err, denied) || len(got) != 1 || got[0].Namespace != "good" {
		t.Errorf("targets %+v, error %v", got, err)
	}
}
