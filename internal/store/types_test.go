package store

import "testing"

func TestCanMove(t *testing.T) {
	states := []State{StateOpen, StateProposing, StateVerifying, StatePROpen, StateRejected, StateFailed}
	allowed := map[[2]State]bool{
		{StateOpen, StateProposing}: true, {StateFailed, StateProposing}: true,
		{StateProposing, StateVerifying}: true, {StateProposing, StateRejected}: true, {StateProposing, StateFailed}: true,
		{StateVerifying, StatePROpen}: true, {StateVerifying, StateRejected}: true, {StateVerifying, StateFailed}: true,
	}
	for _, from := range states {
		for _, to := range states {
			if got := CanMove(from, to); got != allowed[[2]State{from, to}] {
				t.Errorf("CanMove(%s, %s) = %t", from, to, got)
			}
		}
	}
}
