package hostaccounts

import (
	"encoding/json"
	"errors"
	"slices"

	bolt "go.etcd.io/bbolt"
)

// A copy of the broker's state put back later (sifruno-rollback
// --restore-state) serves only the accounts the server has now, and only
// once each record is tied to the copy's own marker file: a record holds its
// ownership marker's inode, and every copy of the file has another one.

// restoredStateProblems names what keeps the broker from working with
// records on a server whose homes folder holds homes: an account the records
// do not know, one with an unfinished change, and one that fits does not
// recognise. Each is a line that starts with the account's username.
func restoredStateProblems(records []record, homes []string, fits func(record) error) []string {
	var out []string
	known := map[string]bool{}
	for _, r := range records {
		known[r.Account.Username] = true
		switch {
		case r.Pending != nil:
			out = append(out, r.Account.Username+": an account change was unfinished, or waited for recovery, when these records were saved")
		case fits(r) != nil:
			out = append(out, r.Account.Username+": in these records, but its Linux user or home was deleted or made again since")
		}
	}
	for _, name := range homes {
		if !known[name] {
			out = append(out, name+": made after these records were saved, so they do not know it")
		}
	}
	slices.Sort(out)
	return out
}

// rebindMarkers writes the markers' identities, by account ID, into the
// stored accounts. It changes nothing else in them, so a record another
// release wrote keeps every field that release knows.
func rebindMarkers(db *bolt.DB, markers map[string]fileIdentity) error {
	return db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(accountBucket)
		if b == nil {
			return ErrRecovery
		}
		for id, marker := range markers {
			next, err := withMarker(b.Get([]byte(id)), marker)
			if err != nil {
				return err
			}
			if err = b.Put([]byte(id), next); err != nil {
				return err
			}
		}
		return nil
	})
}

// withMarker is the stored account raw with marker as its ownership marker.
func withMarker(raw []byte, marker fileIdentity) ([]byte, error) {
	var account, owned map[string]json.RawMessage
	if json.Unmarshal(raw, &account) != nil || json.Unmarshal(account["ownership"], &owned) != nil || owned["marker"] == nil {
		return nil, ErrRecovery
	}
	value, err := json.Marshal(marker)
	if err != nil {
		return nil, err
	}
	owned["marker"] = value
	if account["ownership"], err = json.Marshal(owned); err != nil {
		return nil, err
	}
	out, err := json.Marshal(account)
	if err != nil {
		return nil, err
	}
	if len(out) > maxRecordBytes {
		return nil, errors.New("stored account too large")
	}
	return out, nil
}
