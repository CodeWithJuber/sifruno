//go:build linux

package hostaccounts

import (
	"os"
	"path/filepath"
	"time"

	bolt "go.etcd.io/bbolt"
)

// CheckRestoredState answers what keeps the broker from working on dir, a
// copy of its state folder that no broker has open, with the accounts whose
// homes are in homes; nothing means that it can. With rebind, and only when
// nothing does, it also ties each record to the copy's marker file. dir must
// be root's alone, as the broker's own folder is. A marker is taken for an
// account's only as the broker takes it: root's file, in root's folder, that
// holds the account's tag; the Linux user and the home must be the recorded
// ones.
func CheckRestoredState(dir, homes string, rebind bool) ([]string, error) {
	if authority(dir) != nil || authority(homes) != nil {
		return nil, ErrUnavailable
	}
	if info, e := os.Lstat(dir); e != nil || info.Mode().Perm() != 0700 {
		return nil, ErrUnavailable
	}
	path := filepath.Join(dir, "hostaccounts.db")
	if _, e := trustedFile(path, true); e != nil {
		return nil, ErrUnavailable
	}
	db, e := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second, ReadOnly: !rebind})
	if e != nil {
		return nil, ErrUnavailable
	}
	defer db.Close()
	opts := BrokerOptions{StateDir: dir, HomesDir: homes}
	records, e := (&store{db: db, opts: opts}).records()
	if e != nil {
		return nil, ErrRecovery
	}
	entries, e := os.ReadDir(homes)
	if e != nil {
		return nil, ErrUnavailable
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		// Deletes move homes into the trash, and malware scanning keeps its
		// quarantine beside them; neither is an account's.
		if entry.Name() != trashName && entry.Name() != quarantineName {
			names = append(names, entry.Name())
		}
	}
	native := &linuxSystem{opts: opts}
	markers := map[string]fileIdentity{}
	problems := restoredStateProblems(records, names, func(r record) error {
		marker, e := markerIdentity(native.markerPath(r), r.Tag)
		if e != nil {
			return e
		}
		r.Ownership.Marker = marker
		if e = native.VerifyAccountIdentity(r); e == nil {
			markers[r.Account.ID] = marker
		}
		return e
	})
	if len(problems) != 0 || !rebind {
		return problems, nil
	}
	if e = rebindMarkers(db, markers); e != nil {
		return nil, ErrUnavailable
	}
	return nil, nil
}
