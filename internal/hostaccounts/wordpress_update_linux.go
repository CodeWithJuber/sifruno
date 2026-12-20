//go:build linux

package hostaccounts

import (
	"context"
	"strings"
)

// UpdateWordPress runs the update (wordPressUpdateSteps) with the site's
// own LSPHP CLI and the pinned WP-CLI, as the account's user, each step
// bounded in the account's slice, exactly as the check does. WP-CLI writes
// the new files with the tenant's own rights.
func (n *linuxSystem) UpdateWordPress(ctx context.Context, r record, in UpdateWordPressInput) (UpdateWordPressResult, error) {
	if n.webUID <= 0 || !r.Web.enabled() || !validUpdateWordPress(in) {
		return UpdateWordPressResult{}, ErrUnavailable
	}
	php := wpPHP(r.Web.PHPVersion)
	if info, e := trustedFile(php, false); e != nil || info.Mode().Perm()&0001 == 0 {
		return UpdateWordPressResult{}, ErrUnavailable
	}
	if checkWPCLI() != nil {
		return UpdateWordPressResult{}, ErrUnavailable
	}
	return runWordPressUpdate(in, func(st wordPressCheckStep) ([]byte, int, []byte, error) {
		args := append([]string{"-d", "memory_limit=256M", "-d", "display_errors=stderr", wpcliPath, "--path=" + r.Account.PublicHTML, "--no-color"}, st.args...)
		// Only the version step's stdout is read; the others' progress
		// lines are kept to the cap and dropped.
		stdout := &cappedBuffer{max: maxWordPressListOutput}
		stderr := &tailBuffer{}
		code, e := n.runSiteProgram(ctx, r, r.Account.PublicHTML, php, strings.NewReader(""), stdout, stderr, args...)
		if e != nil {
			return nil, -1, nil, e
		}
		if stdout.over && st.name == "version" {
			return nil, 0, nil, &WordPressUpdateError{Step: st.name, Detail: "WP-CLI printed more than a version"}
		}
		return stdout.b, code, stderr.b, nil
	})
}
