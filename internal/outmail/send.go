package outmail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"sifruno/internal/netguard"
)

// The rules of a send (each has a test in send_test.go):
//   - TLS with a checked certificate, from the first byte or by STARTTLS;
//     a server that offers no STARTTLS gets nothing more: never plain text,
//     and the password is only written once TLS is up;
//   - the connection goes to the resolved IP only when internal/netguard
//     allows it (no loopback, link-local or metadata addresses), with no
//     proxy;
//   - everything up to handing the message over has SendTimeout, the
//     server's answer to it AnswerTimeout, and the caller's own deadline
//     ends either sooner; at most maxFromServer bytes are read;
//   - no line break or control character reaches a command or a header;
//   - the server's words are only in Result.Technical, shortened, with the
//     password and its encodings cut out.
//
// AnswerTimeout is apart because a server may check a message for minutes
// and take it after all: giving up earlier only means not knowing. RFC 5321
// (4.5.3.2.6) names 10 minutes. This is shorter because the panel's checks
// wait for it, and it can be: internal/alerts sends a message that got no
// answer once more and then never again, so a short wait makes no long row
// of copies.
const (
	SendTimeout   = 30 * time.Second
	AnswerTimeout = 2 * time.Minute
	quitTimeout   = 5 * time.Second
	maxFromServer = 256 << 10
	maxTo         = 20
	maxSubject    = 200
	maxText       = 1 << 20
	maxTechnical  = 300
)

// Message is one plain-text email.
type Message struct {
	To      []string
	Subject string
	Text    string
}

// What a send came to.
const (
	Sent             = "sent"
	KindNotSet       = "not-set"
	KindUnreadable   = "unreadable"
	KindInput        = "input"
	KindName         = "name"
	KindLookup       = "lookup"
	KindBlocked      = "blocked"
	KindConnect      = "connect"
	KindTimeout      = "timeout"
	KindCertificate  = "certificate"
	KindTLS          = "tls"
	KindNoStartTLS   = "no-starttls"
	KindNoSignIn     = "no-sign-in"
	KindSignIn       = "sign-in"
	KindSender       = "sender"
	KindRecipient    = "recipient"
	KindMessage      = "message"
	KindUnknown      = "unknown" // handed over, and never answered
	KindConversation = "conversation"
)

// Result is what a send did, in words the panel may show and keep.
type Result struct {
	Delivered bool
	Kind      string
	Reason    string
	// Technical is the step and the server's reply or the error, shortened,
	// without credentials.
	Technical string
	// Refused are the recipients the server would not take while it took
	// others: the message is delivered to the rest.
	Refused []string
}

// Mailer sends through the saved account. Use NewMailer.
type Mailer struct {
	store   *Store
	options options
}

// options are for tests only.
type options struct {
	allowLoopback bool
	roots         *x509.CertPool
	timeout       time.Duration
	answer        time.Duration
}

// NewMailer sends through the account in store.
func NewMailer(store *Store) *Mailer { return &Mailer{store: store} }

// Store is where the account is kept.
func (m *Mailer) Store() *Store { return m.store }

// Account answers the saved account's revision, and whether one is saved.
func (m *Mailer) Account() (uint64, bool, error) {
	s, err := m.store.Read()
	if err != nil {
		return 0, false, err
	}
	return s.Revision, s.Set(), nil
}

// Send sends msg through the saved account and says what happened.
func (m *Mailer) Send(ctx context.Context, msg Message) Result {
	s, err := m.store.Read()
	if err != nil {
		return Result{Kind: KindUnreadable, Reason: "Not sent: the file that keeps the email account is damaged or cannot be read."}
	}
	if !s.Set() {
		return Result{Kind: KindNotSet, Reason: "Not sent: no email account is saved. Enter one under Outgoing email."}
	}
	return send(ctx, s, msg, m.options)
}

// limitedConn ends the connection's reads after maxFromServer bytes, so a
// server cannot fill the panel's memory.
type limitedConn struct {
	net.Conn
	left int
}

func (c *limitedConn) Read(p []byte) (int, error) {
	if c.left <= 0 {
		return 0, errors.New("the server sent too much")
	}
	if len(p) > c.left {
		p = p[:c.left]
	}
	n, err := c.Conn.Read(p)
	c.left -= n
	return n, err
}

func send(caller context.Context, s Settings, msg Message, o options) Result {
	if o.timeout == 0 {
		o.timeout = SendTimeout
	}
	if o.answer == 0 {
		o.answer = AnswerTimeout
	}
	raw, err := compose(s, msg, time.Now())
	if err != nil {
		return Result{Kind: KindInput, Reason: "Not sent: " + err.Error()}
	}
	// ctx limits everything up to handing the message over.
	ctx, cancel := context.WithTimeout(caller, o.timeout)
	defer cancel()
	f := func(step, kind string, err error) Result {
		// The caller's limit closes the connection, so the error at hand may
		// only say that it is closed.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("%w: %w", context.DeadlineExceeded, err)
		}
		return failure(s, o.timeout, step, kind, err)
	}

	dialer := &net.Dialer{Control: netguard.Control(o.allowLoopback)}
	tcp, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(s.Server, strconv.Itoa(s.Port)))
	if err != nil {
		return f("connect", KindConnect, err)
	}
	var conn net.Conn = &limitedConn{Conn: tcp, left: maxFromServer}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	_ = tcp.SetDeadline(deadline)
	// What the caller ends (the panel stopping, the test button's limit) ends
	// the conversation at any point.
	stop := context.AfterFunc(caller, func() { _ = tcp.Close() })
	defer stop()

	config := &tls.Config{ServerName: strings.TrimSuffix(s.Server, "."), MinVersion: tls.VersionTLS12, RootCAs: o.roots}
	if s.Security == SecurityTLS {
		t := tls.Client(conn, config)
		if err := t.HandshakeContext(ctx); err != nil {
			return f("TLS", KindTLS, err)
		}
		conn = t
	}
	c, err := smtp.NewClient(conn, config.ServerName)
	if err != nil {
		return f("greeting", KindConversation, err)
	}
	defer c.Close()
	if err := c.Hello(helloName()); err != nil {
		return f("EHLO", KindConversation, err)
	}
	if s.Security == SecurityStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return Result{Kind: KindNoStartTLS, Reason: "Not sent: the server offers no STARTTLS, and the panel never sends a password or a message without encryption. Check the port: servers that start with TLS usually listen on 465.", Technical: "EHLO: no STARTTLS offered"}
		}
		if err := c.StartTLS(config); err != nil {
			return f("STARTTLS", KindTLS, err)
		}
	}
	ok, offered := c.Extension("AUTH")
	auth := signIn(s, config.ServerName, strings.Fields(strings.ToUpper(offered)))
	if !ok || auth == nil {
		return Result{Kind: KindNoSignIn, Reason: "Not sent: the server offers no way to sign in that the panel knows (PLAIN or LOGIN). Check that the server and port are the ones for sending mail with a password.", Technical: clean(s, "EHLO: AUTH "+offered)}
	}
	if err := c.Auth(auth); err != nil {
		return f("sign-in", KindSignIn, err)
	}
	if err := c.Mail(s.FromAddress); err != nil {
		return f("MAIL FROM", KindSender, err)
	}
	var refused []string
	var refusal error
	accepted := 0
	for _, to := range msg.To {
		if err := c.Rcpt(to); err != nil {
			var reply *textproto.Error
			if !errors.As(err, &reply) {
				return f("RCPT TO", KindConversation, err)
			}
			refused, refusal = append(refused, to), err
			continue
		}
		accepted++
	}
	if accepted == 0 {
		return f("RCPT TO", KindRecipient, refusal)
	}
	w, err := c.Data()
	if err != nil {
		return f("DATA", KindMessage, err)
	}
	if _, err := w.Write(raw); err != nil {
		return f("DATA", KindConversation, err)
	}
	// Close sends the end of the message and reads the server's verdict.
	_ = tcp.SetDeadline(time.Now().Add(o.answer))
	if err := w.Close(); err != nil {
		var reply *textproto.Error
		if errors.As(err, &reply) {
			// Not f: ctx may have ended while the server took its time.
			return failure(s, o.timeout, "end of DATA", KindMessage, err)
		}
		why := "the connection ended before the server answered"
		if errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(caller.Err(), context.DeadlineExceeded) {
			why = "the server did not answer in time"
		}
		return Result{Kind: KindUnknown, Reason: "The message was handed to the mail server, but " + why + ", so it may or may not have arrived.", Technical: clean(s, "end of DATA: "+err.Error())}
	}
	_ = tcp.SetDeadline(time.Now().Add(quitTimeout))
	_ = c.Quit()
	res := Result{Delivered: true, Kind: Sent, Reason: "Sent: the server accepted the message. Whether it arrives is up to the receiving mail service; look in the spam folder if it does not show."}
	if len(refused) > 0 {
		res.Refused = refused
		res.Reason = "Sent, but the server refused " + strings.Join(refused, ", ") + ". The others were accepted."
		res.Technical = clean(s, "RCPT TO: "+refusal.Error())
	}
	return res
}

// failure words what went wrong at a step. kind is what a refusal of that
// step means; a network failure overrides it.
func failure(s Settings, timeout time.Duration, step, kind string, err error) Result {
	var dns *net.DNSError
	var verify *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var reply *textproto.Error
	var timing interface{ Timeout() bool }
	res := Result{Kind: kind, Technical: clean(s, step+": "+err.Error())}
	switch {
	case errors.Is(err, netguard.ErrBlocked):
		res.Kind, res.Reason = KindBlocked, "Not sent: the server name leads to this server itself or to a reserved network address (loopback, link-local or a cloud metadata service), which the panel does not connect to. For a mail server on this machine, use its public name and address."
	// The name comes before the time limit: a resolver that does not answer
	// uses it up, and says nothing about the mail server.
	case errors.As(err, &dns) && dns.IsNotFound:
		res.Kind, res.Reason = KindName, "Not sent: the server name could not be found. Check its spelling."
	case errors.As(err, &dns):
		res.Kind, res.Reason = KindLookup, "Not sent: the server name could not be looked up just now, because this server's DNS resolver did not answer or reported an error. The name may be right. If a later try fails too, check the resolver this server uses (/etc/resolv.conf)."
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || errors.As(err, &timing) && timing.Timeout():
		res.Kind, res.Reason = KindTimeout, fmt.Sprintf("Not sent: the server did not answer within %d seconds. Check the server name, the port, and that a firewall lets this server connect there. A server that starts with TLS (port 465) also looks like this when STARTTLS is chosen.", int(timeout/time.Second))
	case errors.As(err, &verify):
		res.Kind, res.Reason = KindCertificate, "Not sent: the server's certificate is not trusted for this name, so the panel stopped before signing in. Use the name the certificate is for, or give the mail server a certificate from a public authority."
	case errors.As(err, &record):
		res.Kind, res.Reason = KindTLS, "Not sent: the server did not start TLS on this port. A port such as 587 usually needs STARTTLS instead of TLS from the start."
	case errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || step == "connect":
		res.Kind, res.Reason = KindConnect, "Not sent: no connection to the server. Check the server name and port, and that a firewall lets this server connect there."
	case !errors.As(err, &reply) && kind != KindTLS:
		res.Kind, res.Reason = KindConversation, "Not sent: the conversation with the server broke off or was not understood. Check the port and the kind of encryption."
	case kind == KindSignIn:
		res.Reason = "Not sent: the server refused the sign-in. Check the user name and password; some mail services need an app password made for this."
	case kind == KindSender:
		res.Reason = "Not sent: the server refused the sender. Use a From address this account is allowed to send as."
	case kind == KindRecipient:
		res.Reason = "Not sent: the server refused every recipient. Check the addresses, and that this account may send to them."
	case kind == KindMessage:
		res.Reason = "Not sent: the server refused the message itself. Its reply is under Technical details."
	case kind == KindTLS:
		res.Reason = "Not sent: an encrypted connection could not be set up with the server."
	default:
		res.Reason = "Not sent: the server refused the conversation. Its reply is under Technical details."
	}
	if reply != nil && reply.Code/100 == 4 {
		res.Reason += " The server says this is for now; a later try may succeed."
	}
	return res
}

// clean shortens text from outside to one line without the password or any
// form of it a server could echo.
func clean(s Settings, text string) string {
	b64 := base64.StdEncoding.EncodeToString
	for _, secret := range []string{
		b64([]byte("\x00" + s.Username + "\x00" + s.Password)), b64([]byte(s.Password)), s.Password,
	} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[hidden]")
		}
	}
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, "?"))
	if r := []rune(text); len(r) > maxTechnical {
		text = string(r[:maxTechnical]) + "…"
	}
	return text
}

// signIn is PLAIN where the server offers it, else LOGIN, else nil.
func signIn(s Settings, host string, offered []string) smtp.Auth {
	has := func(name string) bool {
		for _, o := range offered {
			if o == name {
				return true
			}
		}
		return false
	}
	switch {
	case has("PLAIN"):
		return smtp.PlainAuth("", s.Username, s.Password, host)
	case has("LOGIN"):
		return &loginAuth{username: s.Username, password: s.Password}
	}
	return nil
}

// loginAuth is AUTH LOGIN, which some servers offer instead of PLAIN. Like
// smtp.PlainAuth it refuses a connection without TLS.
type loginAuth struct {
	username, password string
	asked              int
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

// The server asks for the user name, then the password; the words it asks
// in differ between servers, so the order is what counts.
func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.asked++
	switch a.asked {
	case 1:
		return []byte(a.username), nil
	case 2:
		return []byte(a.password), nil
	}
	return nil, errors.New("the server asked for more than a user name and a password")
}

// helloName is the server's host name for EHLO when it is one, else
// "localhost".
func helloName() string {
	if name, err := os.Hostname(); err == nil && validHost(strings.ToLower(name)) {
		return name
	}
	return "localhost"
}

// compose builds the message: every header value is checked or encoded, so
// nothing given can add a header.
func compose(s Settings, msg Message, now time.Time) ([]byte, error) {
	if len(msg.To) == 0 || len(msg.To) > maxTo {
		return nil, fmt.Errorf("the message needs from 1 to %d recipients.", maxTo)
	}
	to := make([]string, len(msg.To))
	for i, address := range msg.To {
		if !ValidAddress(address) {
			return nil, errors.New("a recipient is not one email address.")
		}
		to[i] = (&mail.Address{Address: address}).String()
	}
	if msg.Subject == "" || len(msg.Subject) > maxSubject || !oneLine(msg.Subject) {
		return nil, errors.New("the subject is not one line of at most 200 bytes.")
	}
	if len(msg.Text) > maxText {
		return nil, errors.New("the message is too large.")
	}
	if !ValidAddress(s.FromAddress) || !oneLine(s.FromName) {
		return nil, errors.New("the saved From address or name cannot be used.")
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, errors.New("the message could not be numbered.")
	}
	from := (&mail.Address{Name: s.FromName, Address: s.FromAddress}).String()
	_, domain, _ := strings.Cut(s.FromAddress, "@")
	// A long name or subject that needs encoding comes as several encoded
	// words; each goes on its own line.
	fold := func(v string) string { return strings.ReplaceAll(v, "?= =?", "?=\r\n =?") }
	from = fold(from)
	subject := fold(mime.QEncoding.Encode("utf-8", msg.Subject))

	var b bytes.Buffer
	for _, h := range [][2]string{
		{"Date", now.Format(time.RFC1123Z)},
		{"From", from},
		{"To", strings.Join(to, ",\r\n ")},
		{"Subject", subject},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	q := quotedprintable.NewWriter(&b)
	if _, err := io.WriteString(q, strings.ToValidUTF8(msg.Text, "?")); err != nil {
		return nil, errors.New("the message could not be put together.")
	}
	if err := q.Close(); err != nil {
		return nil, errors.New("the message could not be put together.")
	}
	return b.Bytes(), nil
}
