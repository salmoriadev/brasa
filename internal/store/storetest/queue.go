package storetest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/salmoriadev/brasa/internal/store"
)

// QueueEnv is an empty queue and what the tests need around it.
type QueueEnv struct {
	Queue store.Queue
	// MaxAttempts is how the queue was configured. It must be at least 2.
	MaxAttempts int
	// Visibility is the time used in the tests. With a real clock, make it as
	// short as the service allows.
	Visibility time.Duration
	// Advance makes time pass, by moving a clock or by waiting.
	Advance func(d time.Duration)
}

// TestQueue runs the tests of store.Queue. Each one calls setup.
func TestQueue(t *testing.T, setup func(t *testing.T) QueueEnv) {
	ctx := context.Background()
	message := func(id string) store.Collected {
		return store.Collected{
			ID: id, Service: "checkout", Module: "example.com/checkout",
			CPU: "c1", Heap: "a1", CollectedAt: Start,
		}
	}
	receive := func(t *testing.T, env QueueEnv) store.Delivery {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		d, err := env.Queue.Receive(ctx, env.Visibility)
		noError(t, err)
		return d
	}
	nothing := func(t *testing.T, env QueueEnv) {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()
		d, err := env.Queue.Receive(ctx, env.Visibility)
		if err == nil {
			t.Fatalf("got %+v, want nothing", d)
		}
		wantError(t, err, context.DeadlineExceeded)
	}

	t.Run("delivers and acknowledges", func(t *testing.T) {
		env := setup(t)
		noError(t, env.Queue.Send(ctx, message("m1")))
		d := receive(t, env)
		equal(t, d.Message, message("m1"))
		equal(t, d.Attempt, 1)
		nothing(t, env)
		noError(t, env.Queue.Ack(ctx, d.Receipt))
		env.Advance(env.Visibility)
		nothing(t, env)
		wantError(t, env.Queue.Ack(ctx, d.Receipt), store.ErrLeaseLost)
	})

	t.Run("redelivers after the visibility", func(t *testing.T) {
		env := setup(t)
		noError(t, env.Queue.Send(ctx, message("m1")))
		first := receive(t, env)
		env.Advance(env.Visibility)
		// The first consumer is late, even before the second one shows up.
		wantError(t, env.Queue.Ack(ctx, first.Receipt), store.ErrLeaseLost)
		wantError(t, env.Queue.Extend(ctx, first.Receipt, env.Visibility), store.ErrLeaseLost)
		second := receive(t, env)
		equal(t, second.Message, message("m1"))
		equal(t, second.Attempt, 2)
		if second.Receipt == first.Receipt {
			t.Fatal("two deliveries with the same receipt")
		}
		wantError(t, env.Queue.Ack(ctx, first.Receipt), store.ErrLeaseLost)
		noError(t, env.Queue.Ack(ctx, second.Receipt))
	})

	t.Run("extends the visibility", func(t *testing.T) {
		env := setup(t)
		noError(t, env.Queue.Send(ctx, message("m1")))
		d := receive(t, env)
		noError(t, env.Queue.Extend(ctx, d.Receipt, 3*env.Visibility))
		env.Advance(2 * env.Visibility)
		nothing(t, env)
		noError(t, env.Queue.Ack(ctx, d.Receipt))
	})

	t.Run("gives up after the last attempt", func(t *testing.T) {
		env := setup(t)
		noError(t, env.Queue.Send(ctx, message("m1")))
		for i := range env.MaxAttempts {
			equal(t, receive(t, env).Attempt, i+1)
			dead, err := env.Queue.DeadLetters(ctx, 10)
			noError(t, err)
			equal(t, len(dead), 0)
			env.Advance(env.Visibility)
		}
		nothing(t, env)
		eventually(t, []store.Collected{message("m1")}, func() ([]store.Collected, error) {
			return env.Queue.DeadLetters(ctx, 10)
		})
	})

	t.Run("the last attempt can still work", func(t *testing.T) {
		env := setup(t)
		noError(t, env.Queue.Send(ctx, message("m1")))
		for range env.MaxAttempts - 1 {
			receive(t, env)
			env.Advance(env.Visibility)
		}
		noError(t, env.Queue.Ack(ctx, receive(t, env).Receipt))
		env.Advance(env.Visibility)
		nothing(t, env)
		dead, err := env.Queue.DeadLetters(ctx, 10)
		noError(t, err)
		equal(t, len(dead), 0)
	})

	t.Run("limits the dead letters", func(t *testing.T) {
		env := setup(t)
		for i := range 3 {
			noError(t, env.Queue.Send(ctx, message(fmt.Sprint("m", i))))
		}
		for range env.MaxAttempts {
			for range 3 {
				receive(t, env)
			}
			env.Advance(env.Visibility)
		}
		nothing(t, env)
		for limit, want := range []int{0, 1, 2, 3, 3} {
			eventually(t, want, func() (int, error) {
				dead, err := env.Queue.DeadLetters(ctx, limit)
				return len(dead), err
			})
		}
	})

	t.Run("resends the dead letters", func(t *testing.T) {
		env := setup(t)
		n, err := env.Queue.Resend(ctx, 10)
		noError(t, err)
		equal(t, n, 0)
		for i := range 3 {
			noError(t, env.Queue.Send(ctx, message(fmt.Sprint("m", i))))
		}
		for range env.MaxAttempts {
			for range 3 {
				receive(t, env)
			}
			env.Advance(env.Visibility)
		}
		nothing(t, env)
		for limit, want := range map[int]int{0: 0, -1: 0} {
			n, err := env.Queue.Resend(ctx, limit)
			noError(t, err)
			equal(t, n, want)
		}
		// Two calls, so that the limit is seen to hold and to be a new start.
		seen := map[string]bool{}
		for _, want := range []int{2, 1} {
			n, err := env.Queue.Resend(ctx, 2)
			noError(t, err)
			equal(t, n, want)
			for range want {
				d := receive(t, env)
				equal(t, d.Attempt, 1)
				equal(t, d.Message, message(d.Message.ID))
				noError(t, env.Queue.Ack(ctx, d.Receipt))
				seen[d.Message.ID] = true
			}
			nothing(t, env)
		}
		equal(t, len(seen), 3)
		dead, err := env.Queue.DeadLetters(ctx, 10)
		noError(t, err)
		equal(t, len(dead), 0)
		_, err = env.Queue.Resend(canceled(), 1)
		wantError(t, err, context.Canceled)
	})

	t.Run("concurrent consumers get different messages", func(t *testing.T) {
		env := setup(t)
		const n = 20
		for i := range n {
			noError(t, env.Queue.Send(ctx, message(fmt.Sprint("m", i))))
		}
		got := make([]string, n)
		for _, err := range race(n, func(i int) error {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			d, err := env.Queue.Receive(ctx, env.Visibility)
			if err != nil {
				return err
			}
			got[i] = d.Message.ID
			return env.Queue.Ack(ctx, d.Receipt)
		}) {
			noError(t, err)
		}
		seen := map[string]bool{}
		for _, id := range got {
			seen[id] = true
		}
		equal(t, len(seen), n)
	})

	t.Run("waits for a message", func(t *testing.T) {
		env := setup(t)
		done := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			_, err := env.Queue.Receive(ctx, env.Visibility)
			done <- err
		}()
		time.Sleep(20 * time.Millisecond)
		noError(t, env.Queue.Send(ctx, message("m1")))
		noError(t, <-done)
	})

	t.Run("wakes up for a redelivery", func(t *testing.T) {
		env := setup(t)
		noError(t, env.Queue.Send(ctx, message("m1")))
		receive(t, env)
		done := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			d, err := env.Queue.Receive(ctx, env.Visibility)
			if err == nil && d.Attempt != 2 {
				err = fmt.Errorf("attempt %d, want 2", d.Attempt)
			}
			done <- err
		}()
		time.Sleep(20 * time.Millisecond)
		env.Advance(env.Visibility)
		noError(t, <-done)
	})

	t.Run("invalid input", func(t *testing.T) {
		env := setup(t)
		noError(t, env.Queue.Send(ctx, message("m1")))
		_, err := env.Queue.Receive(canceled(), env.Visibility)
		wantError(t, err, context.Canceled)
		if _, err := env.Queue.Receive(ctx, 0); err == nil {
			t.Error("a delivery without visibility was accepted")
		}
		wantError(t, env.Queue.Ack(ctx, ""), store.ErrLeaseLost)
	})
}
