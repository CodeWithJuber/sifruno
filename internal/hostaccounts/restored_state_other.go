//go:build !linux

package hostaccounts

// CheckRestoredState needs a Linux server.
func CheckRestoredState(string, string, bool) ([]string, error) { return nil, ErrUnavailable }
