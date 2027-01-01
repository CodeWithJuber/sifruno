//go:build linux

package hostaccounts

import (
	"context"
	"strings"
)

// WordPressAdministrators runs wordPressLoginScript with the site's own LSPHP
// CLI and the pinned WP-CLI, as the account's user, in the account's slice, as
// the update check's steps do. PHP leaves function arguments out of its stack
// traces, so a database password is in none.
func (n *linuxSystem) WordPressAdministrators(ctx context.Context, r record) (wordPressFound, error) {
	if n.webUID <= 0 || !r.Web.enabled() || !validDomain(r.Account.Domain) {
		return wordPressFound{}, ErrUnavailable
	}
	php := wpPHP(r.Web.PHPVersion)
	if info, e := trustedFile(php, false); e != nil || info.Mode().Perm()&0001 == 0 {
		return wordPressFound{}, ErrUnavailable
	}
	if checkWPCLI() != nil {
		return wordPressFound{}, ErrUnavailable
	}
	args := append([]string{"-d", "memory_limit=256M", "-d", "display_errors=stderr", "-d", "zend.exception_ignore_args=1"}, wpcliArgs(r, wordPressLoginArgs(r.Account.Domain)...)...)
	stdout, stderr := &cappedBuffer{max: maxWordPressLoginOutput}, &cappedBuffer{max: maxWordPressLoginOutput}
	code, e := n.runSiteProgram(ctx, r, r.Account.PublicHTML, php, strings.NewReader(""), stdout, stderr, args...)
	if e != nil {
		return wordPressFound{}, e
	}
	return readWordPressLogin(stdout.b, code, stderr.b)
}
