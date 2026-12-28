package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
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

func TestParseRefusesBadValues(t *testing.T) {
	for _, args := range []string{
		"-interval=0s", "-spread=-1s", "-spread=1h", "-concurrency=0", "-concurrency=1000", "-cpu-duration=0s",
		"-cpu-duration=1500ms", "-cpu-duration=1m", "-namespaces=a,,b", "-namespaces=../x", "-lease=", "-unknown", "extra",
	} {
		if _, err := parse([]string{args}, inPod, io.Discard); err == nil {
			t.Errorf("%s was accepted", args)
		}
	}
	if _, err := parse(nil, func(string) string { return "" }, io.Discard); err == nil {
		t.Error("ran without the name of the pod")
	}
}

func TestRunStopsWithoutStorage(t *testing.T) {
	if err := run(t.Context(), nil, inPod, io.Discard); !errors.Is(err, errNoStorage) {
		t.Errorf("error %v", err)
	}
}
