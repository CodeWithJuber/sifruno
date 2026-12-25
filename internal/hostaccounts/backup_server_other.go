//go:build !linux

package hostaccounts

import "context"

// ListServerCopies needs a Linux server.
func ListServerCopies(context.Context, string) ([]ServerCopy, error) { return nil, ErrUnavailable }

// FetchServerCopy needs a Linux server.
func FetchServerCopy(context.Context, string, string, string) error { return ErrUnavailable }
