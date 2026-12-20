//go:build linux

package hostaccounts

import (
	"context"
	"strings"
)

// WordPressUpdates runs the update check (wordPressCheckSteps) with the
// site's own LSPHP CLI and the pinned WP-CLI, as the account's user, each
// step bounded in the account's slice as the install's are.
func (n *linuxSystem) WordPressUpdates(ctx context.Context, r record) (WordPressUpdates, error) {
	if n.webUID <= 0 || !r.Web.enabled() {
		return WordPressUpdates{}, ErrUnavailable
	}
	php := wpPHP(r.Web.PHPVersion)
	if info, e := trustedFile(php, false); e != nil || info.Mode().Perm()&0001 == 0 {
		return WordPressUpdates{}, ErrUnavailable
	}
	if checkWPCLI() != nil {
		return WordPressUpdates{}, ErrUnavailable
	}
	return readWordPressUpdates(func(st wordPressCheckStep) ([]byte, int, []byte, error) {
		// PHP's notices go to stderr, so a tenant's wp-config.php cannot put
		// text into the JSON the check reads from stdout.
		args := append([]string{"-d", "memory_limit=256M", "-d", "display_errors=stderr", wpcliPath, "--path=" + r.Account.PublicHTML, "--no-color"}, st.args...)
		stdout := &cappedBuffer{max: maxWordPressListOutput}
		stderr := &tailBuffer{}
		code, e := n.runSiteProgram(ctx, r, r.Account.PublicHTML, php, strings.NewReader(""), stdout, stderr, args...)
		if e != nil {
			return nil, -1, nil, e
		}
		if stdout.over {
			return nil, 0, nil, &WordPressCheckError{Detail: "WP-CLI printed more than this check reads for " + st.name}
		}
		return stdout.b, code, stderr.b, nil
	})
}

// cappedBuffer keeps at most max bytes and notes that more came; unlike
// tailBuffer it keeps the start, which is where a JSON list begins.
type cappedBuffer struct {
	b    []byte
	max  int
	over bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.max - len(c.b); room < len(p) {
		c.over = true
		if room > 0 {
			c.b = append(c.b, p[:room]...)
		}
		return len(p), nil
	}
	c.b = append(c.b, p...)
	return len(p), nil
}
