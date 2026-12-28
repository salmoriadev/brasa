package collect

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	leasev1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	coordinationv1 "k8s.io/client-go/kubernetes/typed/coordination/v1"
)

// leaseServer keeps one Lease. Unlike the fake of client-go, it refuses an
// update made from an old version, which is what the election relies on.
type leaseServer struct {
	mu      sync.Mutex
	lease   *leasev1.Lease
	version int
}

func (s *leaseServer) holder() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lease == nil || s.lease.Spec.HolderIdentity == nil {
		return ""
	}
	return *s.lease.Spec.HolderIdentity
}

// steal gives the lease to someone else, as when this replica was paused.
func (s *leaseServer) steal(identity string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version++
	s.lease.ResourceVersion = strconv.Itoa(s.version)
	s.lease.Spec.HolderIdentity = &identity
	s.lease.Spec.RenewTime = &metav1.MicroTime{Time: time.Now()}
}

// leaseClient is the connection of one replica, which can be cut.
type leaseClient struct {
	coordinationv1.LeaseInterface // nil: the other methods must not be used
	server                        *leaseServer
	cut                           atomic.Bool
}

func (c *leaseClient) Leases(string) coordinationv1.LeaseInterface { return c }

func (c *leaseClient) reach(ctx context.Context) error {
	if c.cut.Load() {
		sleep(ctx, 5*time.Second) // the timeout of the real client
		return errors.New("the API server does not answer")
	}
	return ctx.Err()
}

var leaseResource = schema.GroupResource{Group: "coordination.k8s.io", Resource: "leases"}

func (c *leaseClient) Get(ctx context.Context, name string, _ metav1.GetOptions) (*leasev1.Lease, error) {
	if err := c.reach(ctx); err != nil {
		return nil, err
	}
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	if c.server.lease == nil {
		return nil, apierrors.NewNotFound(leaseResource, name)
	}
	return c.server.lease.DeepCopy(), nil
}

func (c *leaseClient) Create(ctx context.Context, l *leasev1.Lease, _ metav1.CreateOptions) (*leasev1.Lease, error) {
	return c.write(ctx, l, func(current *leasev1.Lease) bool { return current == nil })
}

func (c *leaseClient) Update(ctx context.Context, l *leasev1.Lease, _ metav1.UpdateOptions) (*leasev1.Lease, error) {
	return c.write(ctx, l, func(current *leasev1.Lease) bool {
		return current != nil && current.ResourceVersion == l.ResourceVersion
	})
}

func (c *leaseClient) write(ctx context.Context, l *leasev1.Lease, allowed func(*leasev1.Lease) bool) (*leasev1.Lease, error) {
	if err := c.reach(ctx); err != nil {
		return nil, err
	}
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	if !allowed(c.server.lease) {
		return nil, apierrors.NewConflict(leaseResource, l.Name, errors.New("the version changed"))
	}
	c.server.version++
	c.server.lease = l.DeepCopy()
	c.server.lease.ResourceVersion = strconv.Itoa(c.server.version)
	return c.server.lease.DeepCopy(), nil
}

// replicas run the election and check that they never work at the same time.
type replicas struct {
	t       *testing.T
	server  *leaseServer
	clients map[string]*leaseClient
	stop    map[string]context.CancelFunc
	wg      sync.WaitGroup
	// wrapUp is how long the work takes to end after its context.
	wrapUp time.Duration

	mu     sync.Mutex
	leader string
	since  time.Time
	terms  int
}

func newReplicas(t *testing.T, wrapUp time.Duration, names ...string) *replicas {
	r := &replicas{t: t, server: &leaseServer{}, wrapUp: wrapUp,
		clients: map[string]*leaseClient{}, stop: map[string]context.CancelFunc{}}
	for _, name := range names {
		client := &leaseClient{server: r.server}
		ctx, stop := context.WithCancel(t.Context())
		r.clients[name], r.stop[name] = client, stop
		election := Election{
			Client: client, Namespace: "brasa", Name: "collector", Identity: name,
			Duration: 15 * time.Second, RenewDeadline: 10 * time.Second, RetryPeriod: 2 * time.Second,
			Log: slog.New(slog.DiscardHandler),
		}
		r.wg.Go(func() {
			if err := election.Lead(ctx, func(ctx context.Context) { r.work(ctx, name) }); err != nil {
				t.Error(err)
			}
		})
	}
	return r
}

func (r *replicas) work(ctx context.Context, name string) {
	r.mu.Lock()
	if r.leader != "" {
		r.t.Errorf("%s started while %s was working", name, r.leader)
	}
	r.leader, r.since = name, time.Now()
	r.terms++
	r.mu.Unlock()

	<-ctx.Done()
	time.Sleep(r.wrapUp)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.leader == name {
		r.leader = ""
	}
}

func (r *replicas) state() (leader string, since time.Time, terms int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.leader, r.since, r.terms
}

// after lets time pass and returns who is working.
func (r *replicas) after(d time.Duration) string {
	time.Sleep(d)
	synctest.Wait()
	leader, _, _ := r.state()
	return leader
}

func (r *replicas) shutdown() {
	for _, stop := range r.stop {
		stop()
	}
	r.wg.Wait()
}

func TestOnlyOneReplicaLeads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReplicas(t, 0, "a", "b", "c")
		leader := r.after(time.Minute)
		if leader == "" || r.after(time.Hour) != leader {
			t.Errorf("the leader changed without a reason")
		}
		if _, _, terms := r.state(); terms != 1 {
			t.Errorf("%d terms", terms)
		}
		r.shutdown()
		if holder := r.server.holder(); holder != "" {
			t.Errorf("%s still holds the lease after the shutdown", holder)
		}
	})
}

func TestLeaderThatIsCutOffStopsBeforeTheNextStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReplicas(t, time.Second, "a", "b")
		first := r.after(time.Minute)
		r.clients[first].cut.Store(true)
		if leader := r.after(14 * time.Second); leader != "" {
			t.Errorf("%s is still working 14s after it was cut off", leader)
		}
		second := r.after(16 * time.Second)
		if second == "" || second == first {
			t.Fatalf("nobody took over from %s: %q", first, second)
		}
		// The first comes back and waits for its turn.
		r.clients[first].cut.Store(false)
		if leader := r.after(time.Minute); leader != second {
			t.Errorf("%q leads, want %s", leader, second)
		}
		r.stop[second]()
		if leader := r.after(30 * time.Second); leader != first {
			t.Errorf("%q leads, want %s", leader, first)
		}
		r.shutdown()
	})
}

func TestShutdownReleasesTheLeaseAfterTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReplicas(t, 3*time.Second, "a", "b")
		first := r.after(time.Minute)
		stopped := time.Now()
		r.stop[first]()
		if r.after(2 * time.Second); r.server.holder() != first {
			t.Error("the lease was released before the work ended")
		}
		second := r.after(8 * time.Second)
		if second == "" || second == first {
			t.Fatalf("nobody took over from %s: %q", first, second)
		}
		// Sooner than the 15s of a lease that has to expire.
		if _, since, _ := r.state(); since.Sub(stopped) > 8*time.Second {
			t.Errorf("the takeover took %s", since.Sub(stopped))
		}
		r.shutdown()
	})
}

func TestLeaseInOtherHandsStopsTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReplicas(t, 0, "a")
		if leader := r.after(time.Minute); leader != "a" {
			t.Fatalf("%q leads", leader)
		}
		r.server.steal("other")
		// One renewal is enough to notice; the library alone would take 10s more.
		if leader := r.after(2500 * time.Millisecond); leader != "" {
			t.Errorf("%s is still working", leader)
		}
		if holder := r.server.holder(); holder != "other" {
			t.Errorf("the lease went from other to %q", holder)
		}
		r.shutdown()
	})
}
