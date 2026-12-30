package main

import (
	"io"
	"strings"
	"testing"
)

func TestLabRequiresExplicitTarget(t *testing.T) {
	for _, args := range []string{
		"-aws",
		"-account 000000000000 -region us-east-1 -run 1234567890abcdef",
		"-aws -run 1234567890abcdef -account 000000000000 -region us-east-1 -kill-processes",
		"-run bad -moto-endpoint http://127.0.0.1:1 -dynamodb-endpoint http://127.0.0.1:2",
		"-kill-processes",
		"-run 1234567890abcdef -moto-endpoint http://127.0.0.1:1 -dynamodb-endpoint http://127.0.0.1:2 -services 11",
	} {
		if err := run(t.Context(), strings.Fields(args), io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
