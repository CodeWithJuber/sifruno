// Package suspendnote keeps, for each suspended website, the reason the
// admin gave when suspending it. The website's customer is shown that
// reason. The panel keeps it in its own state folder; the account service
// has no part in it.
package suspendnote

import "os"

// Store is the panel's record of suspension reasons, kept in one folder of
// the panel's state.
type Store struct{ dir string }

// Open prepares the store in dir and makes the folder when it is missing.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}
