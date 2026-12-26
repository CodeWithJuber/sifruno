package mailcopy

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The few commands of IMAP this program needs, by hand: LOGIN, LIST, CREATE,
// SUBSCRIBE and STATUS of RFC 3501 and 9051, STATUS's SIZE (RFC 8438), and
// APPEND with literals that do not wait (LITERAL+, RFC 7888) and several
// messages in one command (MULTIAPPEND, RFC 3502).

const (
	maxAnswerLine = 64 << 10
	maxAnswers    = 20_000 // untagged ones to one command
	answerWait    = 5 * time.Minute
	dialWait      = 10 * time.Second
	stepWait      = 2 * time.Minute // for 64 KiB of a message to leave
)

// answer is how the server ended a command.
type answer struct {
	word  string        // OK, NO, BAD, or BYE for a connection it closed
	code  string        // "OVERQUOTA" of "[OVERQUOTA]"
	args  string        // what follows the code in the brackets
	retry time.Duration // it said how long to wait
}

func (a answer) ok() bool { return a.word == "OK" }

// detail is the answer without the server's words, which could hold any
// text.
func (a answer) detail() string {
	d := a.word
	if a.code != "" {
		d += " [" + a.code + "]"
	}
	if !detailPattern.MatchString(d) {
		return a.word
	}
	return d
}

// pace keeps the program under the number of commands a minute the server
// allows an account, which the owner's own mail programs share.
type pace struct {
	most  int
	sent  []time.Time // a ring of the last most commands
	next  int
	sleep func(context.Context, time.Duration) error
}

const commandsPerMinute = 1500

func (p *pace) wait(ctx context.Context) error {
	if len(p.sent) < p.most {
		p.sent = append(p.sent, time.Now())
		return ctx.Err()
	}
	if left := time.Until(p.sent[p.next].Add(time.Minute)); left > 0 {
		if err := p.sleep(ctx, left); err != nil {
			return err
		}
	}
	p.sent[p.next] = time.Now()
	p.next = (p.next + 1) % p.most
	return ctx.Err()
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// client is one connection. Any error of it but a tagged answer leaves it
// unusable.
type client struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
	pace *pace
	tag  string // begins every tag of this connection, and nobody can guess it
	n    int
	stop func() bool
}

// connect opens the connection, checks the server's certificate and signs
// in.
func connect(ctx context.Context, s Server, pace *pace) (*client, error) {
	config, err := tlsConfig(s)
	if err != nil {
		return nil, err
	}
	short, cancel := context.WithTimeout(ctx, dialWait)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(short, "tcp", s.Address)
	if err != nil {
		return nil, err
	}
	conn := tls.Client(raw, config)
	if err := conn.HandshakeContext(short); err != nil {
		raw.Close()
		var wrong *tls.CertificateVerificationError
		if errors.As(err, &wrong) {
			var invalid x509.CertificateInvalidError
			if errors.As(err, &invalid) && invalid.Reason == x509.Expired {
				return nil, &Stop{Reason: CertificateEnded}
			}
			return nil, &Stop{Reason: CertificateWrong}
		}
		return nil, err
	}
	var random [8]byte
	rand.Read(random[:])
	c := &client{conn: conn, r: bufio.NewReaderSize(conn, 32<<10), w: bufio.NewWriterSize(conn, 32<<10), pace: pace, tag: "m" + hex.EncodeToString(random[:])}
	// When the broker goes, the connection goes at once, in the middle of a
	// message too: the command it belongs to is then never complete.
	c.stop = context.AfterFunc(ctx, func() { raw.Close() })
	if err := c.signIn(ctx, s); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}

func (c *client) close() {
	c.stop()
	c.conn.Close()
}

// tlsConfig accepts one certificate: the one the broker took from the mail
// server's own file.
func tlsConfig(s Server) (*tls.Config, error) {
	block, _ := pem.Decode([]byte(s.Certificate))
	if block == nil {
		return nil, &Stop{Reason: CertificateWrong}
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, &Stop{Reason: CertificateWrong}
	}
	// Said before the connection: with its certificate ended, Stalwart
	// shows another one, and the reason would read as a wrong certificate.
	if time.Now().After(cert.NotAfter) {
		return nil, &Stop{Reason: CertificateEnded}
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	return &tls.Config{ServerName: s.Host, RootCAs: roots, MinVersion: tls.VersionTLS12}, nil
}

func (c *client) signIn(ctx context.Context, s Server) error {
	c.conn.SetDeadline(time.Now().Add(answerWait))
	line, err := c.line()
	if err != nil {
		return err
	}
	if greeting, ok := strings.CutPrefix(line, "* "); !ok || !parseAnswer(greeting).ok() {
		a := parseAnswer(greeting)
		if a.word == "BYE" {
			return &serverError{a}
		}
		return &Stop{Reason: ServerUnknown}
	}
	user, okUser := quoted(s.User)
	key, okKey := quoted(s.Key)
	if !okUser || !okKey {
		return &Stop{Reason: KeyRefused}
	}
	a, err := c.command(ctx, "LOGIN "+user+" "+key, nil)
	if err != nil {
		return err
	}
	switch {
	case a.ok():
	case a.code == "LIMIT" || a.code == "UNAVAILABLE" || a.code == "INUSE" || a.code == "CONTACTADMIN" || a.code == "SERVERBUG":
		return &serverError{a}
	default:
		return &Stop{Reason: KeyRefused, Detail: a.detail()}
	}
	// What the server can do comes with its OK. To ask for it needs a right
	// of its own in Stalwart, which the copy key does not have, and a
	// command without its right ends the connection without a word.
	can := map[string]bool{}
	if a.code == "CAPABILITY" {
		for word := range strings.FieldsSeq(strings.ToUpper(a.args)) {
			can[word] = true
		}
	}
	if !can["LITERAL+"] || !can["MULTIAPPEND"] || !can["STATUS=SIZE"] && !can["IMAP4REV2"] {
		return &Stop{Reason: ServerUnknown}
	}
	return nil
}

// serverError is an answer that ends the connection, or a refused sign-in
// that may go better later.
type serverError struct{ answer }

func (e *serverError) Error() string { return "the mail server answered " + e.detail() }

// quoted is a string of IMAP. Only what can be printed goes into one; the
// key and the address hold nothing else, and a folder's name is encoded.
func quoted(s string) (string, bool) {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] < ' ' || s[i] > '~' {
			return "", false
		}
		if s[i] == '"' || s[i] == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String(), true
}

func quotedFolder(name string) string {
	q, _ := quoted(encodeUTF7(name))
	return q
}

// begin waits for the pace and gives the command its tag.
func (c *client) begin(ctx context.Context) (string, error) {
	if err := c.pace.wait(ctx); err != nil {
		return "", err
	}
	c.n++
	c.conn.SetDeadline(time.Now().Add(answerWait))
	return c.tag + strconv.Itoa(c.n), nil
}

// command sends one line and reads to its answer.
func (c *client) command(ctx context.Context, line string, untagged func(string)) (answer, error) {
	tag, err := c.begin(ctx)
	if err != nil {
		return answer{}, err
	}
	if _, err := c.w.WriteString(tag + " " + line + "\r\n"); err != nil {
		return answer{}, err
	}
	if err := c.w.Flush(); err != nil {
		return answer{}, c.farewell(err)
	}
	return c.answer(tag, untagged)
}

// answer reads up to the command's own answer. After an error in the middle
// of a literal the server may read a message's lines as commands and answer
// those. Their tags are not ours, so such an answer is never taken for one
// to this command.
func (c *client) answer(tag string, untagged func(string)) (answer, error) {
	for range maxAnswers {
		line, err := c.line()
		if err != nil {
			return answer{}, err
		}
		if rest, ok := strings.CutPrefix(line, tag+" "); ok {
			a := parseAnswer(rest)
			if a.word != "OK" && a.word != "NO" && a.word != "BAD" {
				return answer{}, errAnswer
			}
			return a, nil
		}
		rest, ok := strings.CutPrefix(line, "* ")
		if !ok {
			return answer{}, errAnswer
		}
		if a := parseAnswer(rest); a.word == "BYE" {
			return answer{}, &serverError{a}
		}
		if untagged != nil {
			untagged(rest)
		}
	}
	return answer{}, errAnswer
}

var errAnswer = errors.New("the mail server's answer is not to this command")

// line reads one line of the server, without its end. A literal in it
// (LIST may send a name as one) is put in as a quoted string.
func (c *client) line() (string, error) {
	var b strings.Builder
	for {
		part, err := c.r.ReadSlice('\n')
		if b.Len()+len(part) > maxAnswerLine {
			return "", errAnswer
		}
		b.Write(part)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return "", err
		}
		line := strings.TrimRight(b.String(), "\r\n")
		open := strings.LastIndexByte(line, '{')
		if open < 0 || !strings.HasSuffix(line, "}") || !strings.HasPrefix(line, "* ") {
			return line, nil
		}
		size, err := strconv.ParseUint(line[open+1:len(line)-1], 10, 16)
		if err != nil {
			return line, nil
		}
		if b.Len()+int(size) > maxAnswerLine {
			return "", errAnswer
		}
		literal := make([]byte, size)
		if _, err := io.ReadFull(c.r, literal); err != nil {
			return "", err
		}
		b.Reset()
		b.WriteString(line[:open] + `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(string(literal)) + `"`)
	}
}

// farewell reads what the server said before it hung up, if it did: a BYE
// tells more than a broken pipe.
func (c *client) farewell(err error) error {
	c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for range 100 {
		line, readErr := c.line()
		if readErr != nil {
			return err
		}
		if rest, ok := strings.CutPrefix(line, "* "); ok {
			if a := parseAnswer(rest); a.word == "BYE" {
				return &serverError{a}
			}
		}
	}
	return err
}

var (
	codePattern  = regexp.MustCompile(`^\[([A-Za-z0-9-]{1,40})(?: ([^\]]*))?\]`)
	retryPattern = regexp.MustCompile(`(?i)\bretry in ([0-9]{1,6}) seconds?`)
)

// parseAnswer reads "NO [LIMIT] Too many requests, retry in 40 seconds".
func parseAnswer(s string) answer {
	word, rest, _ := strings.Cut(s, " ")
	a := answer{word: strings.ToUpper(word)}
	if m := codePattern.FindStringSubmatch(rest); m != nil {
		a.code, a.args = strings.ToUpper(m[1]), m[2]
	}
	if m := retryPattern.FindStringSubmatch(rest); m != nil {
		n, _ := strconv.Atoi(m[1])
		a.retry = time.Duration(n) * time.Second
	}
	return a
}

// folders asks for every folder of the mailbox.
func (c *client) folders(ctx context.Context) ([]mailbox, answer, error) {
	var all []mailbox
	bad := false
	a, err := c.command(ctx, `LIST "" "*"`, func(l string) {
		if rest, ok := cutWord(l, "LIST "); ok {
			m, ok := parseList(rest)
			if ok {
				all = append(all, m)
			}
			bad = bad || !ok
		}
	})
	if err == nil && bad {
		return nil, a, &Stop{Reason: ServerUnknown}
	}
	return all, a, err
}

func cutWord(s, word string) (string, bool) {
	if len(s) < len(word) || !strings.EqualFold(s[:len(word)], word) {
		return "", false
	}
	return s[len(word):], true
}

// parseList reads `(\HasNoChildren \Sent) "/" "Sent Items"`.
func parseList(s string) (mailbox, bool) {
	attributes, rest, ok := strings.Cut(s, ") ")
	if !ok || attributes == "" || attributes[0] != '(' {
		return mailbox{}, false
	}
	separator, rest, ok := parseString(rest)
	if !ok || separator != "/" && separator != "" || rest == "" || rest[0] != ' ' {
		return mailbox{}, false
	}
	name, _, ok := parseString(rest[1:])
	if !ok {
		return mailbox{}, false
	}
	if decoded, ok := decodeUTF7(name); ok {
		name = decoded
	}
	return mailbox{name: name, attributes: strings.Fields(strings.ToLower(attributes[1:]))}, true
}

// parseString reads an atom, NIL or a quoted string.
func parseString(s string) (value, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	if s[0] != '"' {
		end := strings.IndexByte(s, ' ')
		if end < 0 {
			end = len(s)
		}
		if strings.EqualFold(s[:end], "NIL") {
			return "", s[end:], true
		}
		return s[:end], s[end:], true
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '"':
			return b.String(), s[i+1:], true
		case '\\':
			if i++; i == len(s) {
				return "", "", false
			}
		}
		b.WriteByte(s[i])
	}
	return "", "", false
}

// status asks for a folder's counts. They are nil if the folder is not
// there.
func (c *client) status(ctx context.Context, folder string) (*Status, answer, error) {
	var found *Status
	a, err := c.command(ctx, "STATUS "+quotedFolder(folder)+" (UIDVALIDITY UIDNEXT MESSAGES SIZE)", func(l string) {
		if rest, ok := cutWord(l, "STATUS "); ok {
			if s, ok := parseStatus(rest); ok {
				found = &s
			}
		}
	})
	if err != nil {
		return nil, a, err
	}
	if a.ok() && found == nil {
		return nil, a, &Stop{Reason: ServerUnknown}
	}
	if !a.ok() {
		found = nil
	}
	return found, a, nil
}

func parseStatus(s string) (Status, bool) {
	_, rest, ok := parseString(s)
	rest = strings.TrimSpace(rest)
	if !ok || len(rest) < 2 || rest[0] != '(' || rest[len(rest)-1] != ')' {
		return Status{}, false
	}
	words := strings.Fields(rest[1 : len(rest)-1])
	var st Status
	seen := map[string]bool{}
	for i := 0; i+1 < len(words); i += 2 {
		name := strings.ToUpper(words[i])
		bits := 32
		if name == "SIZE" {
			bits = 63
		}
		n, err := strconv.ParseUint(words[i+1], 10, bits)
		if err != nil {
			return Status{}, false
		}
		seen[name] = true
		switch name {
		case "UIDVALIDITY":
			st.Validity = uint32(n)
		case "UIDNEXT":
			st.Next = uint32(n)
		case "MESSAGES":
			st.Messages = uint32(n)
		case "SIZE":
			st.Size = int64(n)
		}
	}
	return st, seen["UIDVALIDITY"] && seen["UIDNEXT"] && seen["MESSAGES"] && seen["SIZE"]
}

// add sends a batch as one APPEND. write puts a message's bytes on the
// connection. The command is complete, and does anything at all, only with
// the line end after its last message. So that is held back until every
// message went out as it was measured and the broker is still there.
func (c *client) add(ctx context.Context, folder string, batch []*item, write func(io.Writer, *item) error) (answer, error) {
	tag, err := c.begin(ctx)
	if err != nil {
		return answer{}, err
	}
	w := &steps{c: c}
	if _, err := io.WriteString(w, tag+" APPEND "+quotedFolder(folder)); err != nil {
		return answer{}, c.farewell(err)
	}
	for _, i := range batch {
		head := " (" + strings.Join(i.flags, " ") + ")"
		if !i.date.IsZero() {
			head += ` "` + i.date.Format("_2-Jan-2006 15:04:05 -0700") + `"`
		}
		if _, err := io.WriteString(w, fmt.Sprintf("%s {%d+}\r\n", head, i.size)); err != nil {
			return answer{}, c.farewell(err)
		}
		if err := write(w, i); err != nil {
			if errors.Is(err, errChanged) {
				return answer{}, err
			}
			return answer{}, c.farewell(err)
		}
	}
	if err := c.w.Flush(); err != nil {
		return answer{}, c.farewell(err)
	}
	if err := ctx.Err(); err != nil {
		return answer{}, err
	}
	if _, err := c.w.WriteString("\r\n"); err != nil {
		return answer{}, err
	}
	if err := c.w.Flush(); err != nil {
		return answer{}, c.farewell(err)
	}
	c.conn.SetDeadline(time.Now().Add(answerWait))
	return c.answer(tag, nil)
}

// steps gives each piece its own time to leave, so that a large message may
// take long and a server that stopped reading may not.
type steps struct{ c *client }

func (s *steps) Write(p []byte) (int, error) {
	s.c.conn.SetDeadline(time.Now().Add(stepWait))
	return s.c.w.Write(p)
}
