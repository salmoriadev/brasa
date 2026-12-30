package main

import (
	"context"
	"errors"
	"time"

	"github.com/salmoriadev/brasa/internal/analyze"
	"github.com/salmoriadev/brasa/internal/store/aws"
	"github.com/salmoriadev/brasa/internal/store/files"
	"github.com/salmoriadev/brasa/internal/store/memory"
)

// maxAttempts is how many times a message is delivered before it is given up.
const maxAttempts = 5

var errNoStorage = errors.New("set -moto-endpoint and -dynamodb-endpoint, or use -profiles or -test-storage")

// newStorage returns the storage of the worker.
//
// In the one for tests, only the profiles are on disk. The queue and the findings
// are in the memory of this process: the messages of a collector never get here,
// not even one that uses the same directory, and the findings are lost at the end.
func newStorage(ctx context.Context, c config) (analyze.Storage, error) {
	if c.target.Run != "" {
		session, err := aws.Connect(ctx, c.target, false)
		if err != nil {
			return analyze.Storage{}, err
		}
		profiles, queue, findings, err := session.Open(ctx)
		return analyze.Storage{Profiles: profiles, Queue: queue, Findings: findings}, err
	}
	if c.testStorage == "" {
		if c.target.Moto == "" || c.target.Dynamo == "" {
			return analyze.Storage{}, errNoStorage
		}
		findings, err := aws.OpenFindings(ctx, c.target.Dynamo)
		if err != nil {
			return analyze.Storage{}, err
		}
		profiles, queue, err := aws.Open(ctx, c.target.Moto)
		if err != nil {
			return analyze.Storage{}, err
		}
		return analyze.Storage{Profiles: profiles, Queue: queue, Findings: findings}, nil
	}
	profiles, err := files.Open(c.testStorage)
	if err != nil {
		return analyze.Storage{}, err
	}
	queue, err := memory.NewQueue(memory.SystemClock{}, maxAttempts)
	if err != nil {
		return analyze.Storage{}, err
	}
	return analyze.Storage{Profiles: profiles, Queue: queue, Findings: memory.NewFindings(time.Now)}, nil
}
