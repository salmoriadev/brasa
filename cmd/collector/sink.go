package main

import (
	"context"
	"errors"

	"github.com/salmoriadev/brasa/internal/collect"
)

var errNoStorage = errors.New("no storage is connected to the collector yet, so it cannot run")

// newSink is where the coordinator connects the storage of issue 12.
//
// TODO(coordinator): return the real store.Profiles and store.Queue. Until then
// the command stops here, before it contacts the cluster.
func newSink(context.Context) (collect.Sink, error) {
	return collect.Sink{}, errNoStorage
}
