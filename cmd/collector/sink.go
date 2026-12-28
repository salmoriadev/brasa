package main

import (
	"errors"

	"github.com/salmoriadev/brasa/internal/collect"
	"github.com/salmoriadev/brasa/internal/store/files"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

var errNoStorage = errors.New("no storage: S3 and SQS are not implemented yet, only -test-storage is")

// newSink returns the storage of the collector. The one for tests keeps the
// messages in this process, so no analyzer can read them.
func newSink(testDirectory string) (collect.Sink, error) {
	if testDirectory == "" {
		return collect.Sink{}, errNoStorage
	}
	profiles, err := files.Open(testDirectory)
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
