// Package collect takes short profiles from one pod of each service.
package collect

import (
	"context"

	"github.com/salmoriadev/brasa/internal/finding"
	"github.com/salmoriadev/brasa/internal/store"
)

// Target is the pod chosen for one service.
type Target struct {
	Service   string
	Namespace string
	Pod       string
	// Module is the Go module path, empty when the pod does not declare it.
	Module string
	// BaseURL is the pprof root, such as http://10.0.0.7:6060/debug/pprof.
	BaseURL string
	// Pods are all the ready pods of the service, the chosen one included.
	Pods []Pod
}

// Pod is where a pod runs.
type Pod struct {
	Namespace string
	Name      string
	// NodeIP is the address of its node, as the pod status has it.
	NodeIP string
}

// Discoverer lists one target per service that opted in.
type Discoverer interface {
	Discover(ctx context.Context) ([]Target, error)
}

// Fetcher takes the profiles of one target, within its limits of time and size.
// A profile that could not be taken is nil, and the error says why. Both can be
// set, when only one of the profiles failed.
type Fetcher interface {
	Fetch(ctx context.Context, t Target) (cpu, heap []byte, err error)
}

// Meter tells how much the CPU limit held back each service since the previous
// call, by Target.Service. A service without an answer is missing from the map:
// it has no limit, was seen for the first time, or could not be measured. The
// error says what could not be measured, and the map is valid even so.
type Meter interface {
	Measure(ctx context.Context, targets []Target) (map[string]finding.Throttling, error)
}

// Sink is where the collector delivers: the profiles are stored first, and the
// message that names them is sent after.
type Sink struct {
	Profiles store.Profiles
	Queue    store.Queue
}
