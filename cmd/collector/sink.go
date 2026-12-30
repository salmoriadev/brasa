package main

import (
	"context"
	"errors"

	"github.com/salmoriadev/brasa/internal/collect"
	"github.com/salmoriadev/brasa/internal/store/aws"
	"github.com/salmoriadev/brasa/internal/store/files"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

var errNoStorage = errors.New("set -moto-endpoint or -test-storage")

// newSink returns the storage of the collector. The one for tests keeps the
// messages in this process, so no analyzer can read them.
func newSink(ctx context.Context, c config) (collect.Sink, error) {
	if c.target.Run != "" {
		session, err := aws.Connect(ctx, c.target, false)
		if err != nil {
			return collect.Sink{}, err
		}
		profiles, queue, _, err := session.Open(ctx)
		return collect.Sink{Profiles: profiles, Queue: queue}, err
	}
	if c.testStorage == "" {
		if c.target.Moto == "" {
			return collect.Sink{}, errNoStorage
		}
		profiles, queue, err := aws.Open(ctx, c.target.Moto)
		if err != nil {
			return collect.Sink{}, err
		}
		return collect.Sink{Profiles: profiles, Queue: queue}, nil
	}
	profiles, err := files.Open(c.testStorage)
	if err != nil {
		return collect.Sink{}, err
	}
	// Nobody receives the messages, so the maximum of attempts does not matter.
	queue, err := memory.NewQueue(memory.SystemClock{}, 1)
	if err != nil {
		return collect.Sink{}, err
	}
	return collect.Sink{Profiles: profiles, Queue: queue}, nil
}
