package outmail

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"io"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testPassword = "SYNTHETIC-mail-password+/="

// fake is a small SMTP server on loopback.
type fake struct {
	implicit   bool // TLS from the first byte
	noStartTLS bool
	auth       string // the AUTH line's mechanisms; "" offers none
	replies    map[string]string
	hang       string        // the command that is never answered
	think      time.Duration // before the answer to a message
	echo       bool          // the sign-in refusal repeats what it was sent

	cfg  *tls.Config
	mu   sync.Mutex
	got  []string // every command line, in order
	data string
	// plainAuth is set when a password arrived before TLS.
	plainAuth bool
}

func certificate(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, pool
}

// start runs the server and answers the settings and options to reach it.
func (f *fake) start(t *testing.T) (Settings, options) {
	t.Helper()
	cfg, pool := certificate(t)
	f.cfg = cfg
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var conns []net.Conn
	var mu sync.Mutex
	t.Cleanup(func() {
		_ = l.Close()
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
			wg.Add(1)
			go func() { defer wg.Done(); defer c.Close(); f.serve(c) }()
		}
	}()
	port, _ := strconv.Atoi(l.Addr().String()[strings.LastIndex(l.Addr().String(), ":")+1:])
	security := SecurityStartTLS
	if f.implicit {
		security = SecurityTLS
	}
	return Settings{Server: "127.0.0.1", Port: port, Security: security, Username: "panel@example.test", Password: testPassword, FromName: "Panel", FromAddress: "panel@example.test"}, options{allowLoopback: true, roots: pool, timeout: 3 * time.Second}
}

func (f *fake) serve(c net.Conn) {
	secure := false
	if f.implicit {
		c, secure = tls.Server(c, f.cfg), true
	}
	r := bufio.NewReader(c)
	say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
	// answer says the case's own reply for a command, or the usual one.
	answer := func(command, usual string) {
		if f.hang == command {
			_, _ = io.Copy(io.Discard, c)
			return
		}
		if reply, ok := f.replies[command]; ok {
			say(reply)
			return
		}
		say(usual)
	}
	answer("greeting", "220 fake ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		f.mu.Lock()
		f.got = append(f.got, line)
		f.mu.Unlock()
		verb, _, _ := strings.Cut(strings.ToUpper(line), " ")
		switch verb {
		case "EHLO":
			lines := []string{"fake"}
			if !secure && !f.noStartTLS {
				lines = append(lines, "STARTTLS")
			}
			// Offered before TLS too, as a server that would take the
			// password in plain text.
			if f.auth != "" {
				lines = append(lines, "AUTH "+f.auth)
			}
			for i, l := range lines {
				sep := "-"
				if i == len(lines)-1 {
					sep = " "
				}
				say("250" + sep + l)
			}
		case "STARTTLS":
			say("220 go on")
			c, secure = tls.Server(c, f.cfg), true
			r = bufio.NewReader(c)
		case "AUTH":
			if !secure {
				f.mu.Lock()
				f.plainAuth = true
				f.mu.Unlock()
			}
			if strings.HasPrefix(strings.ToUpper(line), "AUTH LOGIN") {
				for _, ask := range []string{"334 VXNlcm5hbWU6", "334 UGFzc3dvcmQ6"} {
					say(ask)
					next, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line += " " + strings.TrimRight(next, "\r\n")
				}
				f.mu.Lock()
				f.got = append(f.got, line)
				f.mu.Unlock()
			}
			usual := "235 2.7.0 welcome"
			if f.echo {
				usual = "535 5.7.8 no: " + testPassword + " " + strings.TrimPrefix(line, "AUTH PLAIN ") + " " + base64.StdEncoding.EncodeToString([]byte(testPassword))
			}
			answer("AUTH", usual)
		case "MAIL":
			answer("MAIL", "250 ok")
		case "RCPT":
			answer("RCPT", "250 ok")
		case "DATA":
			say("354 go on")
			var data strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				data.WriteString(l)
			}
			f.mu.Lock()
			f.data = data.String()
			f.mu.Unlock()
			if f.hang == "end" {
				return // closed without a verdict
			}
			time.Sleep(f.think)
			answer("end", "250 queued")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

func (f *fake) lines() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.got, "\n")
}

var note = Message{To: "admin@example.test", Subject: "Hello", Text: "A line.\n"}

func noSecret(t *testing.T, r Result) {
	t.Helper()
	all := r.Reason + r.Technical
	for _, s := range []string{testPassword, base64.StdEncoding.EncodeToString([]byte(testPassword)), base64.StdEncoding.EncodeToString([]byte("\x00panel@example.test\x00" + testPassword))} {
		if strings.Contains(all, s) {
			t.Fatalf("the result holds the password: %+v", r)
		}
	}
}

func TestSendBothWaysAndBothSignIns(t *testing.T) {
	for _, c := range []struct {
		implicit bool
		auth     string
	}{{true, "PLAIN LOGIN"}, {false, "PLAIN LOGIN"}, {false, "LOGIN"}, {true, "LOGIN"}} {
		f := &fake{implicit: c.implicit, auth: c.auth}
		s, o := f.start(t)
		r := send(t.Context(), s, note, o)
		if !r.Delivered || r.Kind != Sent {
			t.Fatalf("%+v: %+v", c, r)
		}
		if f.plainAuth || !strings.Contains(f.lines(), "MAIL FROM:<panel@example.test>") || !strings.Contains(f.lines(), "RCPT TO:<admin@example.test>") {
			t.Fatalf("%+v: plain=%v %s", c, f.plainAuth, f.lines())
		}
		if !c.implicit && !strings.Contains(f.lines(), "STARTTLS") {
			t.Fatal("no STARTTLS")
		}
	}
}

func TestNoStartTLSSendsNothingMore(t *testing.T) {
	f := &fake{noStartTLS: true, auth: "PLAIN LOGIN"}
	s, o := f.start(t)
	r := send(t.Context(), s, note, o)
	if r.Delivered || r.Kind != KindNoStartTLS || f.plainAuth || strings.Contains(f.lines(), "AUTH") || strings.Contains(f.lines(), "MAIL") {
		t.Fatalf("%+v: %s", r, f.lines())
	}
}

func TestRefusalsAreWorded(t *testing.T) {
	for _, c := range []struct {
		name  string
		fake  *fake
		kind  string
		words string
	}{
		{"greeting", &fake{replies: map[string]string{"greeting": "554 go away"}}, KindConversation, "refused the conversation"},
		{"sign-in", &fake{auth: "PLAIN", echo: true}, KindSignIn, "refused the sign-in"},
		{"sign-in LOGIN", &fake{auth: "LOGIN", replies: map[string]string{"AUTH": "535 bad " + testPassword}}, KindSignIn, "refused the sign-in"},
		{"no sign-in", &fake{auth: "XOAUTH2"}, KindNoSignIn, "no way to sign in"},
		{"sender", &fake{auth: "PLAIN", replies: map[string]string{"MAIL": "553 not yours"}}, KindSender, "refused the sender"},
		{"recipient", &fake{auth: "PLAIN", replies: map[string]string{"RCPT": "550 nobody"}}, KindRecipient, "refused the address"},
		{"later", &fake{auth: "PLAIN", replies: map[string]string{"RCPT": "451 try later"}}, KindRecipient, "for now"},
		{"message", &fake{auth: "PLAIN", replies: map[string]string{"end": "554 spam"}}, KindMessage, "refused the message"},
		{"lost verdict", &fake{auth: "PLAIN", hang: "end"}, KindUnknown, "may or may not have arrived"},
		{"hangs at once", &fake{auth: "PLAIN", hang: "greeting"}, KindTimeout, "did not answer within 3 seconds"},
		{"hangs at sign-in", &fake{auth: "PLAIN", hang: "AUTH"}, KindTimeout, "did not answer"},
		{"floods", &fake{replies: map[string]string{"greeting": "220-" + strings.Repeat("x", 1<<20)}}, KindConversation, "broke off"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := c.fake
			s, o := f.start(t)
			r := send(t.Context(), s, note, o)
			if r.Delivered || r.Kind != c.kind || !strings.Contains(r.Reason, c.words) || len([]rune(r.Technical)) > maxTechnical+1 {
				t.Fatalf("%+v", r)
			}
			noSecret(t, r)
		})
	}
}

// Who is at fault, and for how long: the alerts try an address again, give
// it up, or stop trying the others, by these two.
func TestRefusalsSayWhatTheyAreAbout(t *testing.T) {
	for _, c := range []struct {
		step, reply     string
		kind            string
		account, forNow bool
	}{
		{"AUTH", "535 no", KindSignIn, true, false},
		{"AUTH", "454 later", KindSignIn, true, true},
		{"MAIL", "451 too many today", KindSender, true, true},
		{"RCPT", "550 nobody", KindRecipient, false, false},
		{"RCPT", "450 greylisted", KindRecipient, false, true},
		{"end", "554 spam", KindMessage, false, false},
	} {
		f := &fake{auth: "PLAIN", replies: map[string]string{c.step: c.reply}}
		s, o := f.start(t)
		if r := send(t.Context(), s, note, o); r.Delivered || r.Kind != c.kind || r.Account != c.account || r.ForNow != c.forNow {
			t.Errorf("%s %s: %+v", c.step, c.reply, r)
		}
	}
	st, err := Open(filepath.Join(t.TempDir(), "outmail"))
	if err != nil {
		t.Fatal(err)
	}
	if r := NewMailer(st).Send(t.Context(), note); r.Kind != KindNotSet || !r.Account {
		t.Errorf("no account: %+v", r)
	}
}

func TestCertificateAndPortKind(t *testing.T) {
	for _, implicit := range []bool{true, false} {
		f := &fake{implicit: implicit, auth: "PLAIN"}
		s, o := f.start(t)
		o.roots = x509.NewCertPool()
		r := send(t.Context(), s, note, o)
		if r.Delivered || r.Kind != KindCertificate || f.plainAuth || strings.Contains(f.lines(), "AUTH P") {
			t.Fatalf("implicit=%v %+v %s", implicit, r, f.lines())
		}
	}
	// TLS from the start against a server that greets in plain text.
	f := &fake{auth: "PLAIN"}
	s, o := f.start(t)
	s.Security = SecurityTLS
	if r := send(t.Context(), s, note, o); r.Kind != KindTLS || !strings.Contains(r.Reason, "STARTTLS") {
		t.Fatalf("%+v", r)
	}
}

func TestRefusedAddressesAndNames(t *testing.T) {
	f := &fake{implicit: true, auth: "PLAIN"}
	s, o := f.start(t)
	o.allowLoopback = false
	for _, server := range []string{"127.0.0.1", "localhost", "169.254.169.254", "100.100.100.200"} {
		s.Server = server
		if r := send(t.Context(), s, note, o); r.Kind != KindBlocked {
			t.Fatalf("%s: %+v", server, r)
		}
	}
	if f.lines() != "" {
		t.Fatal("reached the server")
	}
	s.Server = "nothing.invalid"
	if r := send(t.Context(), s, note, o); r.Kind != KindName && r.Kind != KindLookup {
		t.Fatalf("%+v", r)
	}
	// Nothing listens there.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Server, s.Port = "127.0.0.1", l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	o.allowLoopback = true
	if r := send(t.Context(), s, note, o); r.Kind != KindConnect {
		t.Fatalf("%+v", r)
	}
}

// A server that checks a message for longer than the rest may take is waited
// for, whatever it then says. One that never says is not taken as a refusal,
// and the caller's own limit (the test button's) ends the wait.
func TestTheAnswerHasItsOwnWait(t *testing.T) {
	for _, c := range []struct {
		name, reply                    string
		timeout, think, answer, caller time.Duration
		kind, words                    string
	}{
		{"accepts late", "250 queued", time.Second, 1500 * time.Millisecond, time.Minute, time.Minute, Sent, "accepted"},
		{"refuses late", "554 spam", time.Second, 1500 * time.Millisecond, time.Minute, time.Minute, KindMessage, "refused the message"},
		{"never answers", "250 queued", time.Minute, 2 * time.Second, 100 * time.Millisecond, time.Minute, KindUnknown, "did not answer in time"},
		{"the caller's limit", "250 queued", time.Minute, 2 * time.Second, time.Minute, time.Second, KindUnknown, "did not answer in time"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := &fake{auth: "PLAIN", think: c.think, replies: map[string]string{"end": c.reply}}
			s, o := f.start(t)
			o.timeout, o.answer = c.timeout, c.answer
			ctx, cancel := context.WithTimeout(t.Context(), c.caller)
			defer cancel()
			start := time.Now()
			r := send(ctx, s, note, o)
			if r.Kind != c.kind || r.Delivered != (c.kind == Sent) || !strings.Contains(r.Reason, c.words) {
				t.Fatalf("%+v", r)
			}
			if c.kind == KindUnknown && time.Since(start) >= c.think {
				t.Fatalf("waited %v", time.Since(start))
			}
			noSecret(t, r)
		})
	}
	if AnswerTimeout <= SendTimeout {
		t.Fatal("the answer has no longer wait")
	}
}

// A name that does not exist is a spelling mistake; a resolver that is down
// is not, also when it used up the time for the whole send.
func TestNameLookupFailuresAreToldApart(t *testing.T) {
	for _, c := range []struct {
		err   net.DNSError
		kind  string
		words string
	}{
		{net.DNSError{Err: "no such host", Name: "smtp.example.test", IsNotFound: true}, KindName, "Check its spelling"},
		{net.DNSError{Err: "server misbehaving", Name: "smtp.example.test", IsTemporary: true}, KindLookup, "The name may be right"},
		{net.DNSError{Err: "i/o timeout", Name: "smtp.example.test", IsTimeout: true, IsTemporary: true}, KindLookup, "The name may be right"},
	} {
		dial := &net.OpError{Op: "dial", Net: "tcp", Err: &c.err}
		for _, err := range []error{dial, fmt.Errorf("%w: %w", context.DeadlineExceeded, dial)} {
			if r := failure(Settings{}, SendTimeout, "connect", KindConnect, err); r.Delivered || r.Kind != c.kind || !strings.Contains(r.Reason, c.words) {
				t.Errorf("%v: %+v", err, r)
			}
		}
	}
}

func TestCancelledSendEnds(t *testing.T) {
	f := &fake{hang: "greeting"}
	s, o := f.start(t)
	o.timeout = time.Minute
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	if r := send(ctx, s, note, o); r.Delivered || time.Since(start) > 5*time.Second {
		t.Fatalf("%+v after %v", r, time.Since(start))
	}
}

func TestMessageIsEncodedAndCannotAddHeaders(t *testing.T) {
	f := &fake{implicit: true, auth: "PLAIN"}
	s, o := f.start(t)
	s.FromName = strings.Repeat("Ünïcode ", 12)
	subject := "Sifruno — " + strings.Repeat("ü", 80)
	r := send(t.Context(), s, Message{To: "a@example.test", Subject: subject, Text: "naïve\n.\n.leading dot\n"}, o)
	if !r.Delivered {
		t.Fatalf("%+v", r)
	}
	for _, line := range strings.Split(f.data, "\r\n") {
		if len(line) > 200 {
			t.Fatalf("long line %d", len(line))
		}
	}
	m, err := mail.ReadMessage(strings.NewReader(f.data))
	if err != nil {
		t.Fatal(err)
	}
	var d mime.WordDecoder
	got, _ := d.DecodeHeader(m.Header.Get("Subject"))
	from, err := m.Header.AddressList("From")
	body, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
	if got != subject || err != nil || from[0].Name != s.FromName || m.Header.Get("Auto-Submitted") != "auto-generated" || m.Header.Get("Message-Id") == "" || m.Header.Get("Date") == "" {
		t.Fatalf("%q %v %v", got, from, m.Header)
	}
	if !strings.Contains(string(body), "naïve") || !strings.Contains(string(body), "leading dot") {
		t.Fatalf("body %q", body)
	}
	for _, bad := range []Message{
		{To: "a@example.test", Subject: "x\r\nBcc: c@example.test", Text: "t"},
		{To: "a@example.test\r\nRCPT TO:<c@example.test>", Subject: "x", Text: "t"},
		{To: "A <a@example.test>", Subject: "x", Text: "t"},
		{To: "a@example.test, b@example.test", Subject: "x", Text: "t"},
		{Subject: "x", Text: "t"},
	} {
		if r := send(t.Context(), s, bad, o); r.Kind != KindInput {
			t.Fatalf("%q accepted: %+v", bad, r)
		}
	}
}

func TestStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "outmail")
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	pw := testPassword
	change := Change{Server: "SMTP.example.test", Port: 587, Security: SecurityStartTLS, Username: "u@example.test", FromName: "Panel", FromAddress: "panel@example.test", Password: &pw}
	saved, err := st.Save(change, 0)
	if err != nil || saved.Server != "smtp.example.test" || saved.Revision != 1 || !saved.View().PasswordSaved {
		t.Fatalf("%+v %v", saved.View(), err)
	}
	if _, err := st.Save(change, 0); err != ErrStale {
		t.Fatal(err)
	}
	// The password is kept while the server and user name stay.
	change.Password, change.Port, change.FromName = nil, 465, "Other"
	if saved, err = st.Save(change, 1); err != nil || saved.Password != pw {
		t.Fatal(err)
	}
	for name, alter := range map[string]func(*Change){"server": func(c *Change) { c.Server = "evil.example.test" }, "username": func(c *Change) { c.Username = "other" }} {
		c := change
		alter(&c)
		var fe *FieldError
		if _, err := st.Save(c, 2); !asField(err, &fe) || fe.Field != "password" {
			t.Fatalf("%s: %v", name, err)
		}
		if got, _ := st.Read(); got.Revision != 2 {
			t.Fatal("changed")
		}
	}
	for field, alter := range map[string]func(*Change){
		"server": func(c *Change) { c.Server = "a b" }, "port": func(c *Change) { c.Port = 0 }, "security": func(c *Change) { c.Security = "none" },
		"from_name": func(c *Change) { c.FromName = "a\r\nBcc: x" }, "from_address": func(c *Change) { c.FromAddress = "a@b.test\n" },
		"username": func(c *Change) { c.Username = "a\nb" }, "password": func(c *Change) { p := "a\r\nb"; c.Password = &p },
	} {
		c := change
		alter(&c)
		var fe *FieldError
		if _, err := st.Save(c, 2); !asField(err, &fe) || fe.Field != field {
			t.Fatalf("%s: %v", field, err)
		}
	}
	info := mustStat(t, st.Path())
	if info != 0600 {
		t.Fatalf("mode %o", info)
	}
	removed, err := st.Remove(2)
	if err != nil || removed.Set() || removed.Password != "" || removed.Revision != 3 {
		t.Fatal(err)
	}
	if raw := readFile(t, st.Path()); strings.Contains(raw, pw) {
		t.Fatal("password kept")
	}
	for _, bad := range []string{"{", `{"version":2}`, `{"version":1,"server":"a b"}`, `{"version":1,"extra":true}`} {
		writeFile(t, st.Path(), bad)
		if _, err := st.Read(); err == nil {
			t.Fatalf("%s read", bad)
		}
		if _, err := st.Save(change, 0); err == nil {
			t.Fatalf("%s replaced", bad)
		}
	}
}
