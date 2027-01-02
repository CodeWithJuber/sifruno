package hostaccounts

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	bolt "go.etcd.io/bbolt"
)

// What the installer's options turn on may change with every update. The
// store holds the helper to its folders, its socket and the panel's user
// alone: 0.9.8 compared everything, so it did not start on a server whose
// panel other computers can reach, once --panel-public was new there.
func TestAStoreOpensWithOtherSwitches(t *testing.T) {
	ctx := context.Background()
	s, f, opts := setupStore(t)
	s.close()
	kept := func() (raw map[string]any) {
		t.Helper()
		db, err := bolt.Open(opts.StateDir+"/hostaccounts.db", 0600, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err = db.View(func(tx *bolt.Tx) error { return json.Unmarshal(tx.Bucket(configBucket).Get([]byte("options")), &raw) }); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, c := range []struct{ protect, public bool }{{false, true}, {true, true}, {true, false}, {false, false}} {
		next := opts
		next.ProtectSignins, next.PanelPublic = c.protect, c.public
		again, err := openStore(ctx, next, f)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		if again.opts != next {
			t.Fatalf("the store forgot its switches: %+v", again.opts)
		}
		again.close()
	}
	// A release from before the fix compares them all, so none is stored as on.
	if raw := kept(); raw["ProtectSignins"] != false || raw["PanelPublic"] != false {
		t.Fatalf("stored: %v", raw)
	}
	for name, change := range map[string]func(*BrokerOptions){
		"socket": func(o *BrokerOptions) { o.SocketPath += "2" },
		"homes":  func(o *BrokerOptions) { o.HomesDir += "2" },
		"user":   func(o *BrokerOptions) { o.ControllerUID++ },
	} {
		next := opts
		change(&next)
		if again, err := openStore(ctx, next, f); !errors.Is(err, ErrRecovery) {
			if err == nil {
				again.close()
			}
			t.Fatalf("another %s: %v", name, err)
		}
	}
}

// A server first installed with a switch on has it in its store; 0.9.8 wrote
// PanelPublic there.
func TestAStoreOpensWithASwitchStoredOn(t *testing.T) {
	s, f, opts := setupStore(t)
	err := s.db.Update(func(tx *bolt.Tx) error {
		was := opts
		was.ProtectSignins, was.PanelPublic = true, true
		b, _ := json.Marshal(was)
		return tx.Bucket(configBucket).Put([]byte("options"), b)
	})
	if err != nil {
		t.Fatal(err)
	}
	s.close()
	again, err := openStore(context.Background(), opts, f)
	if err != nil {
		t.Fatal(err)
	}
	again.close()
}
