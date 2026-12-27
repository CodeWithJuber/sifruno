package hostaccounts

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Webmail (issue #158) is a mailbox's mail in the browser, at the mail
// server's own name. The installer puts the program and its vhost there
// (step_webmail in install.sh); the broker does three things for it. It maps
// the name on its listeners (olsweb.Server.WebmailHost). It keeps the
// certificate in step: webmail shows the mail server's to browsers, which the
// web server reads only when it restarts, and talks only to a mail server
// that shows that very certificate, of which it gets the public part. And it
// has webmail forget an address whose mailbox is gone, so the next owner of
// the address does not find the last one's contacts.

// ErrWebmailData refuses a new mailbox while webmail may still hold what an
// earlier mailbox of that address left there. Nothing was made.
var ErrWebmailData = fmt.Errorf("%w: webmail did not remove what an earlier mailbox of the address left", ErrUnavailable)

// webmailSystem is webmail's side on this server (webmail_linux.go).
type webmailSystem interface {
	// Publish gives webmail the public certificate chain the mail server
	// shows, leaf first.
	Publish(chain []byte) error
	// Forget removes everything webmail keeps of an address, or of every
	// address of a domain ("@example.com"). Nothing kept is no error.
	Forget(ctx context.Context, address string) error
}

// ValidWebmailHost reports whether host may be WebOptions.WebmailHost: "" or
// one lowercase DNS name.
func ValidWebmailHost(host string) bool { return host == "" || validDomain(host) }

// validWebmailAddress is a mailbox's whole address, or "@" and a domain for
// all of a domain's.
func validWebmailAddress(address string) bool {
	name, domain, ok := strings.Cut(address, "@")
	return ok && validDomain(domain) && (name == "" || validMailboxName(name))
}

// ErrMailHostName refuses the mail server's own name to a website. It is a
// conflict too: errors.Is(err, ErrConflict) holds.
var ErrMailHostName = fmt.Errorf("%w: the name is the mail server's own", ErrConflict)

// webmailName is whether domain is webmail's name, counting a www. form as
// the name: a website there would be shown the passwords of everyone's mail.
func (s *store) webmailName(domain string) bool {
	return s.web != nil && s.web.WebmailHost != "" && strings.TrimPrefix(domain, "www.") == strings.TrimPrefix(s.web.WebmailHost, "www.")
}

// webmailClean has webmail forget an address before a mailbox is made there.
func (s *store) webmailClean(ctx context.Context, address string) error {
	if s.webmail == nil {
		return nil
	}
	if err := s.webmail.Forget(ctx, address); err != nil {
		logFailure("webmail", "-", "remove what webmail keeps of an address before a mailbox is made there", err)
		return ErrWebmailData
	}
	return nil
}

// webmailForget has webmail forget an address, or a domain's, whose mailbox
// is gone. The mailbox does not come back when that fails: the log says so,
// and webmailClean removes it before the address is used again.
func (s *store) webmailForget(ctx context.Context, address string) {
	if s.webmail == nil {
		return
	}
	if err := s.webmail.Forget(ctx, address); err != nil {
		logFailure("webmail", "-", "remove what webmail keeps of deleted mailboxes (it goes before a mailbox is made there again)", err)
	}
}

// publicChain is the certificates of a file that holds a chain and its key,
// and nothing else of it.
func publicChain(chainAndKey []byte) ([]byte, error) {
	var out bytes.Buffer
	for rest := chainAndKey; ; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type == "CERTIFICATE" && pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: block.Bytes}) != nil {
			return nil, ErrUnavailable
		}
	}
	if out.Len() == 0 {
		return nil, ErrUnavailable
	}
	return out.Bytes(), nil
}

// webmailFollower keeps webmail and the web server on the mail host's
// certificate as it is: after each change the broker makes to it, and once an
// hour for one it did not make.
type webmailFollower struct {
	// reload restarts the web server gracefully (store.reloadWebServer).
	reload       func(context.Context) error
	retry, every time.Duration
	wakeup       chan struct{}
	// shown is the fingerprint the web server read last, "" when unknown.
	shown  string
	failed bool // said in the log, until it is put right
}

func newWebmailFollower(reload func(context.Context) error) *webmailFollower {
	return &webmailFollower{reload: reload, retry: time.Minute, every: time.Hour, wakeup: make(chan struct{}, 1)}
}

// wake says that the certificate changed; it never waits.
func (f *webmailFollower) wake() {
	select {
	case f.wakeup <- struct{}{}:
	default:
	}
}

// run follows until ctx ends.
func (f *webmailFollower) run(ctx context.Context, s *store) {
	for {
		wait := f.every
		if err := f.follow(ctx, s); err != nil {
			wait = f.retry
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-f.wakeup:
		case <-timer.C:
		}
		timer.Stop()
		if ctx.Err() != nil {
			return
		}
	}
}

// follow gives webmail the certificate once the mail server reads it, and
// has the web server read a new one.
func (f *webmailFollower) follow(ctx context.Context, s *store) error {
	shown, err := s.publishMailCertificate(ctx)
	if err == nil && shown != "" && shown != f.shown {
		if err = f.reload(ctx); err == nil {
			f.shown = shown
		}
	}
	if ctx.Err() != nil {
		// The broker is stopping; what it cut short is no failure.
		return err
	}
	switch {
	case err != nil && !f.failed:
		logFailure("webmail", "-", "give webmail the mail host's certificate as it is now (tried again every minute)", err)
	case err == nil && f.failed:
		logFailure("webmail", "-", "webmail has the mail host's certificate again", nil)
	}
	f.failed = err != nil
	return err
}

// webmailStart is called once, before the follower runs, and answers the
// fingerprint of the certificate in the file, "" when there is none to read.
// An earlier broker may have stopped after it wrote a new certificate and
// before Stalwart confirmed it, and only its memory knew that. So Stalwart
// is asked once more before webmail gets it: otherwise webmail would refuse
// a mail server that still shows the one before.
func (s *store) webmailStart() string {
	s.mailTLS.Lock()
	defer s.mailTLS.Unlock()
	if s.mailTLS.system == nil {
		return ""
	}
	s.mailTLS.reloadDue = true
	raw, err := s.mailTLS.system.Read()
	defer clear(raw)
	if err != nil {
		return ""
	}
	c, err := readMailCertificate(raw)
	if err != nil {
		return ""
	}
	return c.Fingerprint
}

// publishMailCertificate gives webmail the public part of the mail host's
// certificate, and answers its fingerprint. While Stalwart has not confirmed
// a new one it still shows the one before, so webmail keeps that too.
// Without a mail server there is nothing to give.
func (s *store) publishMailCertificate(ctx context.Context) (string, error) {
	s.mailTLS.Lock()
	defer s.mailTLS.Unlock()
	if s.webmail == nil || s.mailTLS.system == nil {
		return "", nil
	}
	raw, err := s.mailTLS.system.Read()
	defer clear(raw)
	if errors.Is(err, ErrEmailOff) {
		return "", nil
	}
	if err != nil {
		return "", ErrUnavailable
	}
	if s.mailTLS.reloadDue {
		if s.mailTLS.system.Reload(ctx) != nil {
			return "", ErrUnavailable
		}
		s.mailTLS.reloadDue = false
	}
	c, err := readMailCertificate(raw)
	if err != nil {
		return "", err
	}
	chain, err := publicChain(raw)
	if err != nil {
		return "", err
	}
	if s.webmail.Publish(chain) != nil {
		return "", ErrUnavailable
	}
	return c.Fingerprint, nil
}
