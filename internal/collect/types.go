// Package collect takes short profiles from one pod of each service.
package collect

import (
	"context"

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

// Sink is where the collector delivers: the profiles are stored first, and the
// message that names them is sent after.
type Sink struct {
	Profiles store.Profiles
	Queue    store.Queue
}
