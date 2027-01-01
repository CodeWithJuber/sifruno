//go:build linux

package hostaccounts

import (
	"context"
	"strings"
)

// findPath is GNU find, of the package xargs is in.
const findPath = "/usr/bin/find"

func (c *siteCopier) State(ctx context.Context, r record, set *wordPressLiveKept) (wordPressCopyFound, error) {
	return c.ask(ctx, r, wordPressLiveStateArgs(r, set))
}

func (c *siteCopier) Locked(ctx context.Context, r record) (string, error) {
	if c.tools() != nil {
		return "", ErrUnavailable
	}
	out, code, err := c.e.run(ctx, asSite(r, findPath, wordPressLiveLockedArgs(r.Account.PublicHTML)))
	if err != nil {
		return "", err
	}
	said, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	if said == "" && code != 0 {
		return "", ErrUnavailable
	}
	// A folder it may not even read is an error of find that names it.
	return installDetail([]byte(strings.ReplaceAll(said, r.Account.PublicHTML, "public_html"))), nil
}

func (c *siteCopier) Clear(ctx context.Context, r record, keep []string) error {
	if c.tools() != nil {
		return ErrUnavailable
	}
	for _, args := range wordPressLiveClearArgs(r.Account.PublicHTML, keep) {
		out, code, err := c.e.run(ctx, asSite(r, findPath, args))
		if err != nil {
			return err
		}
		if code != 0 {
			return &WordPressCopyError{Reason: CopyClear, Detail: installDetail(out)}
		}
	}
	return nil
}
