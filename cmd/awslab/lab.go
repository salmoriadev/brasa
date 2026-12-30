package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	"github.com/salmoriadev/brasa/internal/cloudlab"
)

type lab struct {
	cloudlab.Target
	bucket *s3.Client
	queues *sqs.Client
	tables *dynamodb.Client
	out    io.Writer
}

var errOwner = errors.New("run ownership not confirmed")

// Never print SDK errors. They can include request data.
func apiError(err error) string {
	var e interface{ ErrorCode() string }
	if errors.As(err, &e) {
		return e.ErrorCode()
	}
	return ""
}

func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// Each probe knows exactly one name. A delete must pass the same ownership
// check as a listing. No prefix searches or account-wide list permissions.
type probe func(context.Context, bool) (bool, error)

func (l lab) inspect(ctx context.Context, remove bool, output io.Writer) (int, error) {
	name := l.Name()
	count := 0
	var all error
	for _, r := range []struct {
		label string
		probe probe
	}{
		{"bucket " + name, l.inspectBucket},
		{"queue " + name, l.inspectQueue(name)},
		{"queue " + name + "-dlq", l.inspectQueue(name + "-dlq")},
		{"table " + name, l.inspectTable},
	} {
		present, err := r.probe(ctx, remove)
		status := "absent"
		if err != nil {
			status = "unverified"
			if errors.Is(err, errOwner) {
				status = "ownership not confirmed"
			}
			all = errors.Join(all, fmt.Errorf("%s %s", r.label, status))
		} else if present {
			status = "owned"
			count++
		}
		_, writeErr := fmt.Fprintln(output, r.label, status)
		all = errors.Join(all, writeErr)
	}
	return count, all
}

func (l lab) create(ctx context.Context) error {
	// In us-east-1 CreateBucket can succeed for an existing owned name.
	// SQS can also return an existing queue. Never adopt either.
	if n, err := l.inspect(ctx, false, io.Discard); err != nil || n != 0 {
		return errors.New("need four unused, verifiably absent names")
	}
	for _, step := range []struct {
		name   string
		create func(context.Context) error
	}{
		{"bucket", l.createBucket}, {"queues", l.createQueues}, {"table", l.createTable},
	} {
		if step.create(ctx) != nil {
			return fmt.Errorf("could not provision %s, run destroy", step.name)
		}
	}
	if n, err := l.inspect(ctx, false, l.out); err != nil || n != 4 {
		return errors.New("creation not confirmed, run destroy")
	}
	return nil
}

func (l lab) destroy(ctx context.Context) error {
	// Allow a just-interrupted create to become visible.
	if l.Live {
		if err := wait(ctx, 5*time.Second); err != nil {
			return err
		}
	}
	_, removeErr := l.inspect(ctx, true, io.Discard)
	// SQS deletion may take 60s. Always run a separate final inventory,
	// including when an earlier deletion failed.
	for i := 0; i < 30 && removeErr == nil; i++ {
		n, err := l.inspect(ctx, false, io.Discard)
		// A table being deleted loses its tags first, so an error here is
		// not final. Only four confirmed absences end the wait early.
		if n == 0 && err == nil || wait(ctx, 3*time.Second) != nil {
			break
		}
	}
	n, err := l.inspect(ctx, false, l.out)
	if err != nil || n != 0 {
		return errors.Join(removeErr, err, errors.New("cleanup not confirmed, repeat destroy"))
	}
	_, err = fmt.Fprintln(l.out, "no resources remain for", l.Name())
	return err
}
