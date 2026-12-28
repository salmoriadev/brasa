package main

import (
	"errors"
	"time"

	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/files"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

// maxAttempts is how many times a message is delivered before it is given up.
const maxAttempts = 5

var errNoStorage = errors.New("no storage: S3, SQS and DynamoDB are not connected yet, use -profiles or -test-storage")

type storage struct {
	profiles store.Profiles
	queue    store.Queue
	findings store.Findings
}

// newStorage returns the storage of the worker.
//
// In the one for tests, only the profiles are on disk. The queue and the findings
// are in the memory of this process: the messages of a collector never get here,
// not even one that uses the same directory, and the findings are lost at the end.
func newStorage(testDirectory string) (storage, error) {
	if testDirectory == "" {
		return storage{}, errNoStorage
	}
	profiles, err := files.Open(testDirectory)
	if err != nil {
		return storage{}, err
	}
	queue, err := memory.NewQueue(memory.SystemClock{}, maxAttempts)
	if err != nil {
		return storage{}, err
	}
	return storage{profiles: profiles, queue: queue, findings: memory.NewFindings(time.Now)}, nil
}
