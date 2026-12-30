package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/store"
)

func inPod(name string) string {
	return map[string]string{"POD_NAME": "collector-1", "POD_NAMESPACE": "brasa"}[name]
}

func TestParse(t *testing.T) {
	c, err := parse([]string{"-interval=2m", "-spread=10s", "-cpu-duration=3s", "-concurrency=2", "-namespaces=shop,pay,shop"}, inPod, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.schedule.Interval != 2*time.Minute || c.schedule.Spread != 10*time.Second || c.schedule.Concurrency != 2 ||
		c.limits.CPUDuration != 3*time.Second || !slices.Equal(c.namespaces, []string{"pay", "shop"}) || c.leaseNamespace != "brasa" {
		t.Errorf("config %+v", c)
	}
	again, err := parse(nil, inPod, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(c.identity, "collector-1_") || c.identity == again.identity {
		t.Errorf("identities %q and %q", c.identity, again.identity)
	}
}

func TestKubeletIsOffByDefault(t *testing.T) {
	c, err := parse(nil, inPod, io.Discard)
	if err != nil || c.kubelet != nil {
		t.Fatalf("kubelet %+v, %v", c.kubelet, err)
	}
	c, err = parse([]string{"-kubelet-metrics"}, inPod, io.Discard)
	if err != nil || c.kubelet == nil || c.kubelet.InsecureSkipVerify || c.kubelet.Port != 10250 {
		t.Fatalf("kubelet %+v, %v", c.kubelet, err)
	}
	c, err = parse([]string{"-kubelet-metrics", "-kubelet-insecure-tls", "-kubelet-port=10251"}, inPod, io.Discard)
	if err != nil || c.kubelet == nil || !c.kubelet.InsecureSkipVerify || c.kubelet.Port != 10251 {
		t.Fatalf("kubelet %+v, %v", c.kubelet, err)
	}
}

func TestParseRefusesBadValues(t *testing.T) {
	for _, args := range []string{
		"-interval=0s", "-spread=-1s", "-spread=1h", "-concurrency=0", "-concurrency=1000", "-cpu-duration=0s",
		"-cpu-duration=1500ms", "-cpu-duration=1m", "-namespaces=a,,b", "-namespaces=../x", "-lease=", "-unknown", "extra",
		"-kubelet-port=0", "-kubelet-port=65536", "-kubelet-insecure-tls",
	} {
		if _, err := parse([]string{args}, inPod, io.Discard); err == nil {
			t.Errorf("%s was accepted", args)
		}
	}
	if _, err := parse(nil, func(string) string { return "" }, io.Discard); err == nil {
		t.Error("ran without the name of the pod")
	}
}

func TestTestStorage(t *testing.T) {
	c, err := parse([]string{"-test-storage", t.TempDir()}, inPod, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	sink, err := newSink(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	id, err := sink.Profiles.Put(t.Context(), []byte("profile"))
	if err != nil {
		t.Fatal(err)
	}
	if data, err := sink.Profiles.Get(t.Context(), id); err != nil || string(data) != "profile" {
		t.Errorf("profile %q, %v", data, err)
	}
	if err := sink.Queue.Send(t.Context(), store.Collected{ID: "1"}); err != nil {
		t.Error(err)
	}
}

func TestRunStopsWithoutStorage(t *testing.T) {
	if err := run(t.Context(), nil, inPod, io.Discard); !errors.Is(err, errNoStorage) {
		t.Errorf("error %v", err)
	}
}

func TestRefuseMixedStorage(t *testing.T) {
	if _, err := parse([]string{"-test-storage=a", "-moto-endpoint=http://127.0.0.1:5000"}, inPod, io.Discard); err == nil {
		t.Fatal("accepted two storage modes")
	}
}

func TestLabFlags(t *testing.T) {
	live := []string{"-aws", "-account=123456789012", "-region=us-east-1", "-run=1234567890abcdef"}
	parseArgs := func(args []string) (config, error) { return parse(args, inPod, io.Discard) }
	if c, err := parseArgs(live); err != nil || !c.target.Live {
		t.Fatal("complete target", err)
	}
	for _, args := range [][]string{live[1:], live[:3], {"-aws"}, {"-run="}, append(live, "-test-storage=x"), append(live, "-moto-endpoint="), append(live, "-dynamodb-endpoint=http://127.0.0.1:1234")} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}
