package hostaccounts

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestRestoredStateNamesTheAccountsThatDoNotFit(t *testing.T) {
	account := func(name string, p *pending) record {
		return record{Account: Account{ID: name, Username: name}, Pending: p}
	}
	records := []record{account("fits", nil), account("gone", nil), account("busy", &pending{Action: "conflict"})}
	fits := func(r record) error {
		if r.Account.Username == "gone" {
			return ErrRecovery
		}
		return nil
	}
	got := restoredStateProblems(records, []string{"fits", "gone", "busy", "newer"}, fits)
	want := []string{"busy: ", "gone: ", "newer: made after"}
	if !slices.EqualFunc(got, want, strings.HasPrefix) {
		t.Fatalf("%q", got)
	}
	if got = restoredStateProblems(records[:1], []string{"fits"}, fits); got != nil {
		t.Fatalf("accounts that fit: %q", got)
	}
}

// The record may come from a release that knows more fields than this one,
// so everything but the marker stays as it was.
func TestRebindMarkersChangesOnlyTheMarker(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "hostaccounts.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const stored = `{"version":1,"account":{"id":"a","uid":21000,"later":12345678901234567890},"ownership":{"home":{"dev":1,"ino":2},"public":{"dev":1,"ino":3},"marker":{"dev":9,"ino":9},"later":"x"},"later":[1]}`
	if err = db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucket(accountBucket)
		if e != nil {
			return e
		}
		return errors.Join(b.Put([]byte("a"), []byte(stored)), b.Put([]byte("b"), []byte(`{"version":1}`)))
	}); err != nil {
		t.Fatal(err)
	}
	read := func(id string) (out string) {
		_ = db.View(func(tx *bolt.Tx) error { out = string(tx.Bucket(accountBucket).Get([]byte(id))); return nil })
		return out
	}
	// One record without a marker refuses them all.
	if rebindMarkers(db, map[string]fileIdentity{"a": {1, 77}, "b": {1, 78}}) == nil || read("a") != stored {
		t.Fatalf("a damaged record: %s", read("a"))
	}
	if err = rebindMarkers(db, map[string]fileIdentity{"a": {1, 77}}); err != nil {
		t.Fatal(err)
	}
	var got, want any
	if json.Unmarshal([]byte(read("a")), &got) != nil || json.Unmarshal([]byte(strings.Replace(stored, `"marker":{"dev":9,"ino":9}`, `"marker":{"dev":1,"ino":77}`, 1)), &want) != nil {
		t.Fatal("not JSON")
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) || !strings.Contains(read("a"), "12345678901234567890") {
		t.Fatalf("got  %s\nwant %s", read("a"), b)
	}
}
