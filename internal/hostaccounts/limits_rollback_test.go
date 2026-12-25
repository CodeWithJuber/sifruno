package hostaccounts

import (
	"context"
	"encoding/json"
	"testing"

	bolt "go.etcd.io/bbolt"
)

// A release from before the disk limits (0.4.0) reads this one's records
// without them and writes its own rows so: after sifruno-rollback and a
// second update, one account's history holds rows with and without them.
// The broker must start on it, and still refuse limits that really differ.
func TestHistoryAnOlderReleaseWroteOn(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		older []uint64 // the rows the older release wrote
		io    int      // the disk limit those rows and the record name; 0 as that release leaves it out
		opens bool
	}{
		{"it suspended the website", []uint64{3, 4}, 0, true},
		{"it finished a change this one began", []uint64{4}, 0, true},
		{"a disk limit nobody set", []uint64{3, 4}, 100, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f, opts := setupStore(t)
			a := createFixture(t, s)
			a, err := s.setState(ctx, a.ID, StateInput{State: "suspended", ExpectedRevision: a.Revision, Reason: "Older"}, "test operator")
			if err != nil {
				t.Fatal(err)
			}
			writeAsOlder(t, s, a.ID, c.older, c.io)
			if err := s.close(); err != nil {
				t.Fatal(err)
			}
			again, err := openStore(ctx, opts, f)
			if !c.opens {
				if err == nil {
					again.close()
					t.Fatal("the broker accepted a history whose limits differ")
				}
				return
			}
			if err != nil {
				t.Fatalf("the broker does not start: %v", err)
			}
			defer again.close()
			got := listedAccount(t, again, a.ID)
			if got.State != "suspended" || got.Limits != DefaultLimits {
				t.Fatalf("listed %+v", got)
			}
			// This release writes on from there.
			if _, err = again.setPlan(ctx, a.ID, PlanInput{Plan: "gold", Limits: bigger, ExpectedRevision: got.Revision, Reason: "Newer"}, "test operator"); err != nil {
				t.Fatal(err)
			}
			if err = again.db.View(func(tx *bolt.Tx) error { return verifyHistory(tx, recordFor(t, again, a.ID)) }); err != nil {
				t.Fatalf("the history after the next change: %v", err)
			}
		})
	}
}

// writeAsOlder puts io in the place of the disk limits in the account's
// record and in the journal rows named, 0 leaving them out.
func writeAsOlder(t *testing.T, s *store, id string, rows []uint64, io int) {
	t.Helper()
	change := func(b *bolt.Bucket, key []byte, value any, edit func()) error {
		if err := json.Unmarshal(b.Get(key), value); err != nil {
			return err
		}
		edit()
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return b.Put(key, raw)
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		var r record
		if err := change(tx.Bucket(accountBucket), []byte(id), &r, func() { r.Account.Limits.IOMiBPerSecond, r.Account.Limits.IOPS = io, io }); err != nil {
			return err
		}
		for _, sequence := range rows {
			var e operationEvent
			if err := change(tx.Bucket(historyBucket), eventKey(id, sequence), &e, func() {
				e.After.Limits.IOMiBPerSecond, e.After.Limits.IOPS = io, io
				if e.Before != nil {
					e.Before.Limits.IOMiBPerSecond, e.Before.Limits.IOPS = io, io
				}
			}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
