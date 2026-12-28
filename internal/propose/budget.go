package propose

import (
	"fmt"
	"sync"
)

// ledger enforces a Budget over the life of a proposer. The worst case of a call
// is taken before the call and corrected after it, so that calls made at the
// same time cannot pass the limit together.
type ledger struct {
	limit Budget

	mu    sync.Mutex
	calls int
	usd   float64
}

func (l *ledger) reserve(worst float64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.calls >= l.limit.MaxCalls {
		return fmt.Errorf("%w: %d of %d calls used", ErrBudget, l.calls, l.limit.MaxCalls)
	}
	// Written so that a limit that is not a number allows nothing.
	if !(l.usd+worst <= l.limit.MaxCostUSD) {
		return fmt.Errorf("%w: US$ %.4f of %.4f used, and the call could cost %.4f",
			ErrBudget, l.usd, l.limit.MaxCostUSD, worst)
	}
	l.calls++
	l.usd += worst
	return nil
}

// settle replaces the worst case of a call with its real cost.
func (l *ledger) settle(worst, spent float64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.usd = max(0, l.usd-worst+spent)
}
