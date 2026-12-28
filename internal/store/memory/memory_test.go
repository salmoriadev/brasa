package memory

import (
	"context"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/store"
	"github.com/salmoriadev/brasa/internal/store/storetest"
)

func TestQueueContract(t *testing.T) {
	storetest.TestQueue(t, func(t *testing.T) storetest.QueueEnv {
		clock := storetest.NewClock()
		q, err := NewQueue(clock, 3)
		if err != nil {
			t.Fatal(err)
		}
		return storetest.QueueEnv{Queue: q, MaxAttempts: 3, Visibility: time.Minute, Advance: clock.Advance}
	})
}

func TestFindingsContract(t *testing.T) {
	storetest.TestFindings(t, func(_ *testing.T, now func() time.Time) store.Findings {
		return NewFindings(now)
	})
}

func TestQueueNeedsAttempts(t *testing.T) {
	if _, err := NewQueue(SystemClock{}, 0); err == nil {
		t.Fatal("a queue without attempts was accepted")
	}
}

func TestQueueWithSystemClock(t *testing.T) {
	q, err := NewQueue(SystemClock{}, 2)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := q.Send(ctx, store.Collected{ID: "m1"}); err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 2; want++ {
		d, err := q.Receive(ctx, 10*time.Millisecond)
		if err != nil || d.Attempt != want {
			t.Fatalf("got attempt %d and error %v, want attempt %d", d.Attempt, err, want)
		}
	}
}
