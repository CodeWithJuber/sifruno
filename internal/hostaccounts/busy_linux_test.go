//go:build linux

package hostaccounts

import (
	"context"
	"errors"
	"testing"
)

// A request whose time ran out was not a wrong one: "invalid" would send its
// reader to check details that are right.
func TestTimeThatRanOutIsNotInvalid(t *testing.T) {
	n := &linuxSystem{opts: BrokerOptions{HomesDir: t.TempDir()}}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := n.Plan(ended, "shop", firstAccountID); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrInvalid) {
		t.Fatalf("plan: %v", err)
	}
	if _, err := n.TailLog(ended, "shop", "error"); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrInvalid) {
		t.Fatalf("log: %v", err)
	}
	// What is wrong stays so.
	if _, _, err := n.Plan(ended, "No Such Name", firstAccountID); !errors.Is(err, ErrInvalid) {
		t.Fatalf("plan of a wrong name: %v", err)
	}
	if _, err := n.TailLog(ended, "shop", "secrets"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("log of a wrong kind: %v", err)
	}
}
