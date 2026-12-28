package collect

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	coordinationv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

// Election describes the Lease that the replicas compete for.
type Election struct {
	Client    coordinationv1.LeasesGetter
	Namespace string
	Name      string
	// Identity must be different in every process, also after a restart.
	Identity string
	// Duration is how long the others wait before taking over from a leader
	// that went silent. RenewDeadline must be smaller: a leader that cannot
	// renew stops first. RetryPeriod is the time between attempts.
	Duration, RenewDeadline, RetryPeriod time.Duration
	Log                                  *slog.Logger
}

// Lead calls work whenever this process is the leader, until ctx ends. The
// context given to work ends as soon as the lease is lost, and work must then
// return. The lease is released only after that, so another replica never
// starts while this one is still working.
func (e Election) Lead(ctx context.Context, work func(context.Context)) error {
	for ctx.Err() == nil {
		if err := e.campaign(ctx, work); err != nil {
			return err
		}
	}
	return nil
}

// campaign waits for the lease, leads once and gives the lease back.
func (e Election) campaign(ctx context.Context, work func(context.Context)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lease := &resourcelock.LeaseLock{
		LeaseMeta:  metav1.ObjectMeta{Namespace: e.Namespace, Name: e.Name},
		Client:     e.Client,
		LockConfig: resourcelock.ResourceLockConfig{Identity: e.Identity},
	}
	lock := &watchedLock{Interface: lease, lost: cancel}

	var (
		mu       sync.Mutex
		over     bool
		finished chan struct{} // nil when work never started
	)
	elector, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
		Name:          e.Name,
		Lock:          lock,
		LeaseDuration: e.Duration,
		RenewDeadline: e.RenewDeadline,
		RetryPeriod:   e.RetryPeriod,
		// Off on purpose. The library would release before the work stops, and
		// would only tell the work to stop after trying to release, which takes
		// long when the API server does not answer.
		ReleaseOnCancel: false,
		Callbacks: leaderelection.LeaderCallbacks{
			// The library calls it in a goroutine, maybe after Run returned.
			OnStartedLeading: func(leading context.Context) {
				mu.Lock()
				if over {
					mu.Unlock()
					return
				}
				done := make(chan struct{})
				finished = done
				mu.Unlock()
				defer close(done)
				e.Log.Info("leading", "identity", e.Identity)
				work(leading)
			},
			OnStoppedLeading: func() {},
		},
	})
	if err != nil {
		return fmt.Errorf("leader election: %w", err)
	}
	elector.Run(ctx)

	mu.Lock()
	over = true
	started := finished
	mu.Unlock()
	if started != nil {
		<-started
		e.Log.Info("stopped leading", "identity", e.Identity)
	}
	if lock.held.Load() {
		if err := e.release(ctx, lease); err != nil {
			e.Log.Warn("lease not released, it will expire", "error", err)
		}
	}
	return nil
}

// release empties the lease if it is still ours, so that another replica does
// not have to wait for it to expire.
func (e Election) release(ctx context.Context, lease resourcelock.Interface) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), e.RenewDeadline)
	defer cancel()
	record, _, err := lease.Get(ctx)
	if err != nil {
		return err
	}
	if record.HolderIdentity != e.Identity {
		return errors.New("it belongs to another replica")
	}
	now := metav1.Now()
	// The update fails if the lease changed since it was read.
	return lease.Update(ctx, resourcelock.LeaderElectionRecord{
		LeaseDurationSeconds: 1,
		AcquireTime:          now,
		RenewTime:            now,
		LeaderTransitions:    record.LeaderTransitions,
	})
}

// watchedLock ends the leadership when the lease is seen in other hands. The
// library alone would keep the work running until the renewal deadline, which
// matters for a process that was paused while another one took over.
type watchedLock struct {
	resourcelock.Interface
	held atomic.Bool
	lost func()
}

func (l *watchedLock) Get(ctx context.Context) (*resourcelock.LeaderElectionRecord, []byte, error) {
	record, raw, err := l.Interface.Get(ctx)
	if err == nil && record.HolderIdentity != l.Identity() && l.held.Swap(false) {
		l.lost()
	}
	return record, raw, err
}

func (l *watchedLock) Create(ctx context.Context, record resourcelock.LeaderElectionRecord) error {
	err := l.Interface.Create(ctx, record)
	if err == nil {
		l.held.Store(true)
	}
	return err
}

func (l *watchedLock) Update(ctx context.Context, record resourcelock.LeaderElectionRecord) error {
	err := l.Interface.Update(ctx, record)
	if err == nil {
		l.held.Store(true)
	}
	return err
}
