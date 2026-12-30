package github

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/salmoriadev/brasa/internal/verify"
)

func TestPublishRequiresTestPackages(t *testing.T) {
	for _, pkgs := range []*verify.TestPackages{nil, {}, {Tested: []string{"p"}}, {Tested: []string{"p"}, Excluded: []string{"q"}}, {Tested: []string{"p"}, Excluded: []string{"p"}, ExcludedCount: 1}} {
		s := newSetup(t)
		s.p.Result.Packages = pkgs
		if _, err := s.client.Publish(t.Context(), s.p); !errors.Is(err, ErrNotAccepted) || s.fake.count("POST /repos") != 0 {
			t.Errorf("packages %+v: %v", pkgs, err)
		}
	}
}

func TestPackageListsInBody(t *testing.T) {
	r := accepted(t)
	for i := range 100 {
		r.Packages.Excluded = append(r.Packages.Excluded, fmt.Sprintf("storage%d", i))
	}
	r.Packages.ExcludedCount = 100
	text := render(t, Publication{Result: r})
	for _, want := range []string{"Tested (1)", "Excluded (100)", "storage0", "90 more", "binary"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(text, "storage99") {
		t.Error("unbounded package list")
	}
}
