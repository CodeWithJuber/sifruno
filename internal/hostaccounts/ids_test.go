package hostaccounts

import (
	"context"
	"testing"

	bolt "go.etcd.io/bbolt"
)

// A deleted account's files outside its home, in /tmp for one, stay its
// UID's: the next account must not be given it, also after a restart of the
// broker and with the newest account gone.
func TestANewAccountNeverGetsADeletedOnesID(t *testing.T) {
	s, f := webStore(t)
	ctx := context.Background()
	first := createFixtureNamed(t, s, "firstacct", "first.test")
	second := createFixtureNamed(t, s, "secondacct", "second.test")
	for _, a := range []Account{second, first} {
		if _, err := s.delete(ctx, a.ID, DeleteInput{ExpectedRevision: a.Revision, Reason: "x"}, "test operator"); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.users) != 0 {
		t.Fatal("the fixture still has users")
	}
	third := createFixtureNamed(t, s, "thirdacct", "third.test")
	if third.UID != second.UID+1 || third.GID != third.UID {
		t.Fatalf("the third account has %d; the deleted ones had %d and %d", third.UID, first.UID, second.UID)
	}
	if last, err := s.highestID(); err != nil || last != third.UID {
		t.Fatal(last, err)
	}
	// A row that cannot be read refuses the create: the ID it names is not known.
	if err := s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(historyBucket).Put(eventKey(first.ID, 1), []byte("{}")) }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.create(ctx, CreateInput{Username: "fourthacct", Domain: "fourth.test", Reason: "x"}, "test operator"); err == nil {
		t.Fatal("created without knowing the IDs given before")
	}
}

func TestNextID(t *testing.T) {
	full := map[int]bool{}
	for id := firstAccountID; id <= lastAccountID; id++ {
		full[id] = true
	}
	for _, c := range []struct {
		used map[int]bool
		last int
		want int
	}{
		{nil, 0, firstAccountID},
		{map[int]bool{firstAccountID: true}, 0, firstAccountID + 1},
		{nil, firstAccountID + 4, firstAccountID + 5},
		{map[int]bool{firstAccountID + 5: true, firstAccountID + 6: true}, firstAccountID + 4, firstAccountID + 7},
		{map[int]bool{firstAccountID: true}, lastAccountID, firstAccountID + 1},
		{full, firstAccountID + 4, 0},
	} {
		if got := nextID(c.used, c.last); got != c.want {
			t.Errorf("after %d: %d, want %d", c.last, got, c.want)
		}
	}
}
