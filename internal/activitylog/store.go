// Package activitylog keeps the panel's record of changes: who changed
// what, and when. The Activity page shows it to an admin. The panel keeps
// it in its own state folder.
package activitylog

import "os"

// Store is the panel's record of changes, kept in one folder of the panel's
// state.
type Store struct{ dir string }

// Open prepares the store in dir and makes the folder when it is missing.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}
